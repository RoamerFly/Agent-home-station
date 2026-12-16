package rvcbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"wechat-bot/internal/localinput"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/ownerjob"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
)

const Name = "project_workspace_rvc"

func Tool(a Approval) mcptools.Tool {
	var voices, models, noIndex []string
	for _, v := range a.Selected.Items() {
		if v.Mode == "convert" {
			voices = append(voices, v.ID)
			if !v.Indexed {
				noIndex = append(noIndex, v.ID)
			}
		} else if v.Mode == "separate" {
			models = append(models, v.ID)
		}
	}
	props := map[string]any{
		"path":             map[string]any{"type": "string", "description": "授权项目内音频的相对路径"},
		"resource_version": map[string]string{"type": "string"},
		"output":           map[string]string{"type": "string", "description": "换声用新 WAV 路径，分离用文件名前缀，如 歌曲 将另存 歌曲-vocals.wav 等。父目录须已存在"},
		"timeout_seconds":  map[string]any{"type": "integer", "minimum": 0, "default": 0},
	}
	var modes []string
	if len(voices) > 0 {
		modes = append(modes, "convert")
		props["voice_id"] = map[string]any{"type": "string", "enum": voices}
		props["pitch"] = map[string]any{"type": "integer", "default": 0, "description": "升降半音数"}
		props["resample_sr"] = map[string]any{"type": "integer", "default": 0, "description": "0 或至少 16000"}
		props["f0_method"] = map[string]any{"type": "string", "enum": []string{"rmvpe", "pm"}}
		props["index_rate"] = map[string]any{"type": "number", "minimum": 0, "maximum": 1, "description": "有索引默认 0.75，无索引只允许 0。无索引声线 " + strings.Join(noIndex, "、")}
		props["rms_mix_rate"] = map[string]any{"type": "number", "minimum": 0, "maximum": 1, "default": 1}
		props["protect"] = map[string]any{"type": "number", "minimum": 0, "maximum": 0.5, "default": 0.33}
	}
	if len(models) > 0 {
		modes = append(modes, "separate")
		props["model"] = map[string]any{"type": "string", "enum": models}
		props["device"] = map[string]any{"type": "string", "enum": []string{"auto", "cpu", "cuda"}}
		props["tta"] = map[string]string{"type": "boolean"}
		props["params"] = map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "pymss 推理参数，如 batch_size=2。只传标量，不传路径"}
		props["tracks"] = map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "默认另存全部音轨。补存时按 remaining_tracks 指定原轨文件名，会重新分离"}
	}
	props["mode"] = map[string]any{"type": "string", "enum": modes}
	schema, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"mode", "path", "output"}, "properties": props})
	return mcptools.Tool{Name: Name, InputSchema: schema, Description: "仅按本轮明确请求处理有权使用的项目音频。convert 用 voice_id 换声，separate 用 model 分离人声与伴奏。用正斜线相对路径。只新建 WAV，不自动发送。逐轨报告保存状态，部分成功时先核对文件和操作记录，不能自动重试。"}
}

type common struct {
	Mode     string `json:"mode"`
	Path     string `json:"path"`
	Resource string `json:"resource_version,omitempty"`
	Output   string `json:"output"`
	Timeout  int64  `json:"timeout_seconds"`
}
type conversion struct {
	common
	Voice    string  `json:"voice_id"`
	Pitch    int     `json:"pitch"`
	Resample int     `json:"resample_sr"`
	Method   string  `json:"f0_method"`
	Rate     float64 `json:"index_rate"`
	RMS      float64 `json:"rms_mix_rate"`
	Protect  float64 `json:"protect"`
}
type separation struct {
	common
	Model  string   `json:"model"`
	Device string   `json:"device"`
	TTA    bool     `json:"tta"`
	Params []string `json:"params,omitempty"`
	Tracks []string `json:"tracks,omitempty"`
}
type operation struct {
	common
	item      Choice
	args      []string
	tracks    []string
	effective any
}

func validTrack(name string) bool {
	return fs.ValidPath(name) && filepath.IsLocal(name) && filepath.Base(name) == name && !strings.ContainsAny(name, ":\\") && strings.EqualFold(filepath.Ext(name), ".wav")
}

var parameter = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]*=[a-zA-Z0-9_+.,-]+$`)

func parse(a Approval, raw json.RawMessage) (operation, error) {
	var header struct {
		Mode  string `json:"mode"`
		Voice string `json:"voice_id"`
		Model string `json:"model"`
	}
	var op operation
	if json.Unmarshal(raw, &header) != nil {
		return op, tooltask.ErrInvalid
	}
	for _, item := range a.Selected.Items() {
		if item.Mode == header.Mode && (item.Mode == "convert" && item.ID == header.Voice || item.Mode == "separate" && item.ID == header.Model) {
			op.item = item
			break
		}
	}
	if op.item.ID == "" {
		return op, ErrAccess
	}
	if op.item.Mode == "convert" {
		q := conversion{Method: "rmvpe", RMS: 1, Protect: 0.33}
		if op.item.Indexed {
			q.Rate = 0.75
		}
		if tooltask.Decode(raw, &q) != nil || !strings.EqualFold(filepath.Ext(q.Output), ".wav") || q.Method != "rmvpe" && q.Method != "pm" || q.Resample != 0 && q.Resample < 16000 || q.Rate < 0 || q.Rate > 1 || !op.item.Indexed && q.Rate != 0 || q.RMS < 0 || q.RMS > 1 || q.Protect < 0 || q.Protect > 0.5 {
			return op, tooltask.ErrInvalid
		}
		op.common, op.effective = q.common, q
		op.args = []string{"--voice", q.Voice, "--version", op.item.Version, "--pitch", strconv.Itoa(q.Pitch), "--resample-sr", strconv.Itoa(q.Resample), "--f0-method", q.Method, "--index-rate", fmt.Sprint(q.Rate), "--rms-mix-rate", fmt.Sprint(q.RMS), "--protect", fmt.Sprint(q.Protect)}
	} else {
		q := separation{Device: "auto"}
		if tooltask.Decode(raw, &q) != nil || !slices.Contains([]string{"auto", "cpu", "cuda"}, q.Device) {
			return op, tooltask.ErrInvalid
		}
		op.common, op.effective, op.tracks = q.common, q, q.Tracks
		op.args = []string{"--model", q.Model, "--device", q.Device}
		if q.TTA {
			op.args = append(op.args, "--tta")
		}
		for _, v := range q.Params {
			if !parameter.MatchString(v) {
				return op, tooltask.ErrInvalid
			}
			op.args = append(op.args, "--param", v)
		}
		for i, n := range q.Tracks {
			if !validTrack(n) || slices.Contains(q.Tracks[:i], n) {
				return op, tooltask.ErrInvalid
			}
		}
	}
	if op.Timeout < 0 || op.Timeout > int64((1<<63-1)/time.Second) || !fs.ValidPath(op.Output) || !filepath.IsLocal(op.Output) || strings.ContainsAny(op.Output, "\\:") || op.Output == "." {
		return op, tooltask.ErrInvalid
	}
	switch strings.ToLower(filepath.Ext(op.Path)) {
	case ".wav", ".flac", ".mp3", ".m4a", ".ogg", ".aac", ".opus", ".wma", ".aiff", ".aif", ".ac3", ".alac", ".mp4", ".webm", ".mkv", ".mov":
	default:
		return op, errors.New("请提供项目内音频或含音轨的视频文件，例如 WAV、FLAC、MP3、M4A、MP4")
	}
	return op, nil
}

func Invoke(ctx context.Context, a Approval, project string, pkg portablebridge.Package, in portablebridge.Input, raw json.RawMessage, save portablebridge.Save) (string, error) {
	op, e := parse(a, raw)
	if e != nil {
		return "", e
	}
	if save == nil || pkg.Directory != a.Tool.Directory || in.Validate == nil || in.Watch == nil || in.Validate(ctx) != nil {
		return "", ErrAccess
	}
	var files pins
	defer files.close()
	c, e := files.approved(a, project)
	if e != nil {
		return "", e
	}
	current, e := files.choice(c, op.Mode, op.item.ID)
	if e != nil || current != op.item {
		return "", ErrAccess
	}
	in.Path, in.Resource, in.MaxBytes = op.Path, op.Resource, math.MaxInt64
	target := "converted.wav"
	if op.Mode == "separate" {
		target = "stems"
	}
	return pkg.Execute(ctx, in, func(input, tmp string) ([]string, error) {
		args := []string{op.Mode, "--config", a.Source, "--input", input, "--output", filepath.Join(tmp, target), "--timeout", strconv.FormatInt(op.Timeout, 10) + "s"}
		return append(args, op.args...), nil
	}, func(data []byte, runErr error, digest, revision, tmp string) (string, error) {
		if runErr != nil {
			return "", errors.New("RVC 处理失败，请核对音频、模型和推理参数，检查本机任务状态后再操作")
		}
		return op.publish(ctx, data, digest, revision, filepath.Join(tmp, target), in.Validate, save)
	})
}

type track struct {
	File    string  `json:"file"`
	SHA     string  `json:"sha256"`
	Rate    int     `json:"sample_rate"`
	Seconds float64 `json:"seconds"`
}
type product struct {
	track
	Output string `json:"output"`
	Task   string `json:"task_id"`
	Size   int64  `json:"bytes"`
}
type receipt struct {
	Job     ownerjob.Status `json:"job"`
	OK      bool            `json:"ok"`
	Input   string          `json:"input_sha256"`
	Version string          `json:"version"`
	Voice   string          `json:"voice_id"`
	Model   string          `json:"model"`
	Files   []track         `json:"files"`
}

func (o operation) publish(ctx context.Context, data []byte, digest, revision, target string, validate func(context.Context) error, save portablebridge.Save) (string, error) {
	var r receipt
	if json.Unmarshal(data, &r) != nil || !r.OK || r.Job.ID == "" || r.Job.State != "completed" || r.Input != digest {
		return "", tooltask.ErrChanged
	}
	if o.Mode == "convert" {
		if len(r.Files) != 1 || r.Files[0].File != filepath.Base(target) || r.Job.SHA != r.Files[0].SHA || r.Voice != o.item.ID || r.Version != o.item.Version {
			return "", tooltask.ErrChanged
		}
	} else if len(r.Files) < 2 || r.Model != o.item.ID {
		return "", tooltask.ErrChanged
	}
	byName := map[string]track{}
	var names []string
	for _, v := range r.Files {
		if !validTrack(v.File) || v.Rate <= 0 || v.Seconds <= 0 || byName[v.File].File != "" {
			return "", tooltask.ErrChanged
		}
		byName[v.File] = v
		names = append(names, v.File)
	}
	if len(o.tracks) > 0 {
		for _, n := range o.tracks {
			if _, ok := byName[n]; !ok {
				return "", errors.New("指定音轨不存在，请核对上次分离回执中的文件名")
			}
		}
		names = o.tracks
	}
	saved := []product{}
	result := map[string]any{"state": "completed", "rvc_job_id": r.Job.ID, "input_sha256": digest, "resource_version": revision, "version": o.item.Version, "effective": o.effective, "available_tracks": len(r.Files)}
	for i, n := range names {
		if validate(ctx) != nil {
			return "", ErrAccess
		}
		path, output := target, o.Output
		if o.Mode == "separate" {
			path = filepath.Join(target, n)
			output += "-" + n
		}
		v := byName[n]
		src, e := localinput.Open(path)
		if e != nil {
			return "", tooltask.ErrChanged
		}
		id, e := save.Verified(path, output, src.Size, v.SHA)
		src.Close()
		if e != nil {
			result["state"] = "partial"
			if len(saved) == 0 {
				result["state"] = "not_saved"
			}
			result["unconfirmed_output"] = output
			result["remaining_tracks"] = names[i:]
			result["message"] = "请核对目标文件和项目写入记录，禁止自动重试。补存分轨时用新的前缀和 tracks 指定未保存的音轨。"
			break
		}
		saved = append(saved, product{v, output, id, src.Size})
	}
	result["files"] = saved
	result["saved"] = len(saved)
	b, e := json.Marshal(result)
	return string(b), e
}
