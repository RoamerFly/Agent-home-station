// Package audiobridge processes an authorized WAV copy. Only the calling
// application can publish the verified product through its project grant.
package audiobridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
)

const Name = "project_workspace_audio"

var ErrAccess = errors.New("请核对音频工坊版本、项目读取和新建文件授权")

func Discover(directory string, catalog pluginhost.ToolCatalog) (portablebridge.Approval, portablebridge.Package) {
	return portablebridge.Discover(directory, "audio-workshop", ">=0.1.4 <0.2.0", catalog)
}

func Tool() mcptools.Tool {
	return mcptools.NewTool(Name, "在获准的项目中裁剪整数 PCM WAV 或转单声道，另存 16 位 WAV。path 和 output 用项目相对路径和正斜线，目标必须是新文件。start_seconds 默认 0，省略 duration_seconds 保留到结尾，channels 默认 preserve。直接调用，不要通过普通文件读取传送音频。", `{"type":"object","additionalProperties":false,"required":["path","output"],"properties":{"path":{"type":"string"},"output":{"type":"string"},"resource_version":{"type":"string"},"start_seconds":{"type":"number","minimum":0},"duration_seconds":{"type":"number","exclusiveMinimum":0},"channels":{"type":"string","enum":["preserve","mono"]}}}`)
}

type request struct {
	Path     string   `json:"path"`
	Output   string   `json:"output"`
	Resource string   `json:"resource_version,omitempty"`
	Start    float64  `json:"start_seconds,omitempty"`
	Duration *float64 `json:"duration_seconds,omitempty"`
	Channels string   `json:"channels,omitempty"`
}

type verification struct {
	Format   string `json:"format"`
	Rate     int    `json:"sample_rate"`
	Channels int    `json:"channels"`
	Frames   int64  `json:"frames"`
	Bits     int    `json:"bits_per_sample"`
}
type product struct {
	Size     int64        `json:"size"`
	Digest   string       `json:"sha256"`
	Verified verification `json:"verification"`
}
type coverage struct {
	Start     float64  `json:"start_seconds"`
	Requested *float64 `json:"requested_duration_seconds"`
	Duration  float64  `json:"actual_duration_seconds"`
	First     int64    `json:"start_frame"`
	Frames    int64    `json:"frames"`
	EOF       bool     `json:"eof"`
}

type Save func(path string, source io.Reader, size int64, digest string) (string, error)

func Invoke(ctx context.Context, p portablebridge.Package, in portablebridge.Input, raw json.RawMessage, save Save) (string, error) {
	var q request
	if tooltask.Decode(raw, &q) != nil || save == nil || q.Start < 0 || q.Duration != nil && *q.Duration <= 0 || strings.EqualFold(q.Path, q.Output) {
		return "", tooltask.ErrInvalid
	}
	for _, path := range []string{q.Path, q.Output} {
		if !fs.ValidPath(path) || !filepath.IsLocal(path) || strings.ContainsAny(path, "\\:") || !strings.EqualFold(filepath.Ext(path), ".wav") {
			return "", tooltask.ErrInvalid
		}
	}
	if q.Channels == "" {
		q.Channels = "preserve"
	}
	if q.Channels != "mono" && q.Channels != "preserve" {
		return "", tooltask.ErrInvalid
	}
	in.Path, in.Resource, in.MaxBytes = q.Path, q.Resource, 512<<20
	args := func(input, tmp string) ([]string, error) {
		a := []string{"--input", input, "--output", filepath.Join(tmp, "result.wav"), "--start", strconv.FormatFloat(q.Start, 'g', -1, 64), "--channels", q.Channels}
		if q.Duration != nil {
			a = append(a, "--duration", strconv.FormatFloat(*q.Duration, 'g', -1, 64))
		}
		return a, nil
	}
	return p.Execute(ctx, in, args, func(stdout []byte, runErr error, digest, revision, tmp string) (string, error) {
		var r struct {
			OK       bool      `json:"ok"`
			Input    string    `json:"input_sha256"`
			Outputs  []product `json:"outputs"`
			Coverage coverage  `json:"coverage"`
		}
		if runErr != nil || json.Unmarshal(stdout, &r) != nil || !r.OK || r.Input != digest || len(r.Outputs) != 1 {
			return "", errors.New("音频处理失败，请检查 PCM WAV 文件和裁剪范围，输入和输出分别限 512 MiB")
		}
		o := r.Outputs[0]
		v := o.Verified
		if v.Format != "wav" || v.Bits != 16 || v.Rate < 1 || v.Rate > 384000 || v.Channels < 1 || v.Channels > 8 || q.Channels == "mono" && v.Channels != 1 || v.Frames < 1 || v.Frames > 1_000_000_000 || v.Frames != r.Coverage.Frames || o.Size > 512<<20 || o.Size != 44+2*v.Frames*int64(v.Channels) {
			return "", tooltask.ErrChanged
		}
		file, e := localinput.Open(filepath.Join(tmp, "result.wav"))
		if e != nil {
			return "", tooltask.ErrChanged
		}
		defer file.Close()
		h := sha256.New()
		if n, e := io.Copy(h, io.NewSectionReader(file, 0, file.Size)); e != nil || n != o.Size || fmt.Sprintf("%x", h.Sum(nil)) != o.Digest {
			return "", tooltask.ErrChanged
		}
		task, e := save(q.Output, file, o.Size, o.Digest)
		if e != nil {
			return "", e
		}
		b, e := json.Marshal(map[string]any{"state": "completed", "task_id": task, "output": q.Output, "input_sha256": digest, "resource_version": revision, "coverage": r.Coverage, "product": o})
		return string(b), e
	})
}
