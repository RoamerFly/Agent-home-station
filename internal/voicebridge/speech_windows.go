package voicebridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/ownerjob"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/voiceregistry"
)

const Name = "project_workspace_voice"

func Tool(a Approval, project string) mcptools.Tool {
	var p pins
	defer p.close()
	voices, err := p.approved(a, project)
	if err != nil {
		return mcptools.Tool{}
	}
	var profiles []string
	for _, v := range voices {
		view := v.View()
		profiles = append(profiles, fmt.Sprintf("%s（默认 %s，语速 %g 至 %g）", v.ID, view.Language, view.Min, view.Max))
	}
	data, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"text", "voice_id", "output"}, "properties": map[string]any{
		"text":            map[string]any{"type": "string", "minLength": 1},
		"voice_id":        map[string]any{"type": "string", "enum": strings.Split(a.IDs, ",")},
		"output":          map[string]any{"type": "string", "description": "新的 WAV 文件，使用项目相对路径和正斜线"},
		"speed":           map[string]any{"type": "number", "description": "按登记范围填写，通常默认 1"},
		"language":        map[string]any{"type": "string", "description": "默认使用登记值，可选 auto、all_zh、en、ja、ko、yue 等 GPT-SoVITS 语言代码"},
		"timeout_seconds": map[string]any{"type": "integer", "minimum": 0, "default": 300, "description": "0 表示工具不限时"},
	}})
	return mcptools.Tool{Name: Name, InputSchema: data, Description: "仅按主人明确要求用本机 GPT-SoVITS 登记声线合成文字，另存新 WAV，不覆盖或发送。长文本分段指定不同文件名。可用声线编号 " + strings.Join(profiles, "、")}
}

type request struct {
	Text     string   `json:"text"`
	Voice    string   `json:"voice_id"`
	Output   string   `json:"output"`
	Language string   `json:"language"`
	Speed    *float64 `json:"speed"`
	Timeout  int64    `json:"timeout_seconds"`
}

func Synthesize(ctx context.Context, a Approval, project string, pkg portablebridge.Package, in portablebridge.Input, raw json.RawMessage, save portablebridge.Save) (string, error) {
	q := request{Timeout: 300}
	if tooltask.Decode(raw, &q) != nil || strings.TrimSpace(q.Text) == "" || strings.ContainsRune(q.Text, 0) || !fs.ValidPath(q.Output) || !filepath.IsLocal(q.Output) || strings.ContainsAny(q.Output, "\\:") || !strings.EqualFold(filepath.Ext(q.Output), ".wav") || q.Timeout < 0 || q.Timeout > int64((1<<63-1)/time.Second) || q.Language != "" && !voiceregistry.ValidLanguage(q.Language) {
		return "", tooltask.ErrInvalid
	}
	if save == nil || pkg.Directory != a.Tool.Directory || in.Validate == nil || in.Watch == nil || in.Validate(ctx) != nil {
		return "", ErrAccess
	}
	var p pins
	defer p.close()
	selected, e := p.approved(a, project)
	if e != nil {
		return "", e
	}
	idx := slices.IndexFunc(selected, func(v voiceregistry.Voice) bool { return v.ID == q.Voice })
	if idx < 0 {
		return "", ErrAccess
	}
	v := selected[idx]
	for _, path := range []string{v.GPT, v.SoVITS, v.Reference, v.Prompt} {
		if _, e = p.open(path); e != nil {
			return "", e
		}
	}
	profile := v.View()
	if q.Language == "" {
		q.Language = profile.Language
	}
	speed := min(profile.Max, max(1.0, profile.Min))
	if q.Speed != nil {
		speed = *q.Speed
	}
	if speed < profile.Min || speed > profile.Max {
		return "", fmt.Errorf("该声线的登记语速范围为 %g 至 %g", profile.Min, profile.Max)
	}
	args := []string{"synthesize", "--config", a.Source, "--voice", q.Voice, "--text", q.Text, "--language", q.Language, "--speed", strconv.FormatFloat(speed, 'g', -1, 64), "--timeout", strconv.FormatInt(q.Timeout, 10) + "s"}
	return pkg.Generate(ctx, args, in.Validate, in.Watch, func(data []byte, path string) (string, error) {
		var r struct {
			OK       bool            `json:"ok"`
			Job      ownerjob.Status `json:"job"`
			Rate     int             `json:"sample_rate"`
			Seconds  float64         `json:"seconds"`
			Speed    float64         `json:"speed"`
			Voice    string          `json:"voice_id"`
			Language string          `json:"text_language"`
		}
		if json.Unmarshal(data, &r) != nil || !r.OK || r.Job.State != "completed" || r.Job.ID == "" || r.Rate <= 0 || r.Seconds <= 0 || r.Speed != speed || r.Voice != q.Voice || r.Language != q.Language {
			return "", tooltask.ErrChanged
		}
		f, e := p.open(path)
		if e != nil || f.Size <= 44 {
			return "", tooltask.ErrChanged
		}
		task, e := save.Verified(path, q.Output, f.Size, r.Job.SHA)
		if e != nil {
			return "", e
		}
		b, e := json.Marshal(map[string]any{"state": "completed", "task_id": task, "speech_job_id": r.Job.ID, "output": q.Output, "bytes": f.Size, "sha256": r.Job.SHA, "sample_rate": r.Rate, "seconds": r.Seconds, "speed": speed, "language": q.Language, "voice_id": q.Voice})
		return string(b), e
	})
}
