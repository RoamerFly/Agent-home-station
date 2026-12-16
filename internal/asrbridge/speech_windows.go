package asrbridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
)

const SpeechName = "project_workspace_synthesize"

func (p *pins) phonemizerDigest(ctx context.Context, dir string) (string, error) {
	bad := errors.New("请核对发音器目录中的 libespeak-ng.dll 和 espeak-ng-data")
	if strings.HasPrefix(dir, `\\`) {
		return "", bad
	}
	digest := sha256.New()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", bad
	}
	dll, data := false, false
	add := func(name string) error {
		h, e := p.hash(ctx, filepath.Join(dir, name))
		if e == nil {
			fmt.Fprintf(digest, "%s\x00%s\n", name, h)
		}
		return e
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.EqualFold(filepath.Ext(name), ".dll") {
			if add(name) != nil {
				return "", bad
			}
			dll = dll || strings.EqualFold(name, "libespeak-ng.dll")
		}
		if strings.EqualFold(name, "espeak-ng-data") && entry.IsDir() {
			e := filepath.WalkDir(filepath.Join(dir, name), func(path string, d fs.DirEntry, e error) error {
				if e != nil || d.Type()&fs.ModeSymlink != 0 {
					return bad
				}
				if d.IsDir() {
					return nil
				}
				rel, e := filepath.Rel(dir, path)
				if e != nil {
					return bad
				}
				data = true
				return add(rel)
			})
			if e != nil {
				return "", bad
			}
		}
	}
	if !dll || !data {
		return "", bad
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

func (a Approval) ConfirmSpeech(ctx context.Context, tool portablebridge.Approval, project string, create bool) error {
	if a == (Approval{}) {
		return nil
	}
	if !create || tool != a.Tool || !a.Allowed(project) || a.PhonemizerHash == "" {
		return ErrAccess
	}
	checked, e := InspectSpeech(ctx, tool, a.Source)
	if e != nil || checked != a {
		return ErrAccess
	}
	return nil
}

func SpeechTool() mcptools.Tool {
	return mcptools.NewTool(SpeechName, "将指定文字用本机 Kokoro 合成 PCM16 WAV，output 用项目相对路径和正斜线，必须为新文件。仅保存，不发送。默认中文、声线 zf_xiaobei、语速 1、CPU、4 线程。长文本可分段，逐一指定不同文件名。", `{"type":"object","additionalProperties":false,"required":["text","output"],"properties":{"text":{"type":"string","minLength":1},"output":{"type":"string"},"voice":{"type":"string"},"language":{"type":"string"},"speed":{"type":"number","exclusiveMinimum":0},"threads":{"type":"integer","minimum":1},"timeout_seconds":{"type":"integer","minimum":1},"backend":{"type":"string","enum":["cpu","cuda","vulkan","hip","rocm","metal","webgpu","best"]}}}`)
}

type speechRequest struct {
	Text     string  `json:"text"`
	Output   string  `json:"output"`
	Language string  `json:"language"`
	Voice    string  `json:"voice"`
	Speed    float64 `json:"speed"`
	Backend  string  `json:"backend"`
	Threads  int     `json:"threads"`
	Timeout  int     `json:"timeout_seconds"`
}

func Synthesize(ctx context.Context, a Approval, pkg portablebridge.Package, in portablebridge.Input, raw json.RawMessage, save portablebridge.Save) (string, error) {
	q := speechRequest{Backend: "cpu", Threads: 4, Timeout: 300, Speed: 1, Language: "zh"}
	if tooltask.Decode(raw, &q) != nil || save == nil || strings.TrimSpace(q.Text) == "" || strings.ContainsRune(q.Text, 0) || q.Threads <= 0 || q.Timeout <= 0 || q.Speed <= 0 || !fs.ValidPath(q.Output) || !filepath.IsLocal(q.Output) || strings.ContainsAny(q.Output, "\\:") || !strings.EqualFold(filepath.Ext(q.Output), ".wav") {
		return "", tooltask.ErrInvalid
	}
	if a.Tool.Descriptor == "" || a.PhonemizerHash == "" || pkg.Directory != a.Tool.Directory || in.Validate == nil || in.Validate(ctx) != nil {
		return "", ErrAccess
	}
	var files pins
	defer files.close()
	current, e := files.inspectAudio(ctx, a.Tool, a.Source, true)
	if e != nil || current != a {
		return "", ErrAccess
	}
	args := []string{"synthesize", "--engine", a.Engine, "--model", a.Model, "--phonemizer", a.Phonemizer, "--text", q.Text, "--language", q.Language, "--voice", q.Voice, "--backend", q.Backend, "--threads", strconv.Itoa(q.Threads), "--speed", strconv.FormatFloat(q.Speed, 'g', -1, 64), "--timeout", strconv.Itoa(q.Timeout) + "s"}
	return pkg.Generate(ctx, args, in.Validate, in.Watch, func(data []byte, path string) (string, error) {
		var r struct {
			OK      bool    `json:"ok"`
			Task    string  `json:"task"`
			Size    int64   `json:"bytes"`
			SHA     string  `json:"sha256"`
			Rate    int     `json:"sample_rate"`
			Seconds float64 `json:"seconds"`
			Speed   float64 `json:"speed"`
			Voice   string  `json:"voice"`
			Backend string  `json:"backend"`
			Threads int     `json:"threads"`
		}
		// Tool.exe checked PCM16 structure before reporting this digest.
		if json.Unmarshal(data, &r) != nil || !r.OK || r.Task != "tts" || r.Size <= 44 || r.Seconds <= 0 || r.Rate <= 0 || r.Speed != q.Speed {
			return "", tooltask.ErrChanged
		}
		task, e := save.Verified(path, q.Output, r.Size, r.SHA)
		if e != nil {
			return "", e
		}
		b, e := json.Marshal(map[string]any{"state": "completed", "task_id": task, "output": q.Output, "bytes": r.Size, "sha256": r.SHA, "sample_rate": r.Rate, "seconds": r.Seconds, "speed": r.Speed, "language": q.Language, "voice": r.Voice, "threads": r.Threads, "backend": r.Backend})
		return string(b), e
	})
}
