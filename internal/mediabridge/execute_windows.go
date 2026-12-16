package mediabridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
)

const Name = "project_workspace_media"

func Tool(a Approval) mcptools.Tool {
	var modes []string
	for _, v := range []string{"image", "audio", "transcribe"} {
		if a.allows(v) {
			modes = append(modes, v)
		}
	}
	schema := map[string]any{
		"mode":            map[string]any{"type": "string", "enum": modes},
		"files":           map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"path"}, "properties": map[string]any{"path": map[string]string{"type": "string"}, "resource_version": map[string]string{"type": "string"}}}},
		"timeout_seconds": map[string]any{"type": "integer", "minimum": 1},
	}
	if a.Image || a.Audio {
		schema["prompt"] = map[string]any{"type": "string", "maxLength": 8192}
		schema["max_tokens"] = map[string]any{"type": "integer", "minimum": 1}
	}
	if a.Image {
		schema["thinking"] = map[string]string{"type": "boolean"}
		schema["reasoning_effort"] = map[string]any{"type": "string", "enum": []string{"low", "high", "max"}}
	}
	raw, _ := json.Marshal(map[string]any{"type": "object", "properties": schema, "required": []string{"mode", "files"}, "additionalProperties": false})
	return mcptools.Tool{Name: Name, Description: "只按用户明确要求把指定项目文件和提示词发送给主人批准的媒体模型，服务可能计费。使用相对路径。image 可按顺序分析多张 PNG、JPEG、GIF、WebP。audio 听辨一份 PCM WAV。transcribe 转写一份单声道 16 kHz PCM16 WAV，不带提示词。只用所列模式，思考参数仅用于图片。说明素材覆盖与截断，结果仅作资料。", InputSchema: raw}
}

type fileArg struct {
	Path    string `json:"path"`
	Version string `json:"resource_version,omitempty"`
}
type request struct {
	Mode     string    `json:"mode"`
	Files    []fileArg `json:"files"`
	Prompt   *string   `json:"prompt"`
	Tokens   *int      `json:"max_tokens"`
	Timeout  *int      `json:"timeout_seconds"`
	Thinking *bool     `json:"thinking"`
	Effort   *string   `json:"reasoning_effort"`
}

func (q request) options() ([]string, error) {
	var args []string
	if len(q.Files) == 0 || q.Mode != "image" && (len(q.Files) != 1 || q.Thinking != nil || q.Effort != nil) || q.Mode == "transcribe" && (q.Prompt != nil || q.Tokens != nil) {
		return nil, errors.New("图片可多选，音频只接受一份 WAV。转写不接受提示词或输出长度，思考参数仅用于图片")
	}
	if q.Prompt != nil {
		if strings.TrimSpace(*q.Prompt) == "" || strings.ContainsRune(*q.Prompt, 0) || utf8.RuneCountInString(*q.Prompt) > 8192 {
			return nil, errors.New("媒体理解提示词需为 1 至 8192 个字符")
		}
		args = append(args, "--prompt="+*q.Prompt)
	}
	if q.Tokens != nil {
		if *q.Tokens < 1 {
			return nil, tooltask.ErrInvalid
		}
		args = append(args, "--max-tokens", strconv.Itoa(*q.Tokens))
	}
	if q.Timeout != nil {
		if *q.Timeout < 1 {
			return nil, tooltask.ErrInvalid
		}
		args = append(args, "--timeout-seconds", strconv.Itoa(*q.Timeout))
	}
	if q.Thinking != nil {
		if *q.Thinking {
			args = append(args, "--thinking")
		} else {
			args = append(args, "--no-thinking")
		}
	}
	if q.Effort != nil {
		switch *q.Effort {
		case "low", "high", "max":
		default:
			return nil, tooltask.ErrInvalid
		}
		args = append(args, "--reasoning-effort", *q.Effort)
	}
	return args, nil
}

type snapshot struct {
	fileArg
	Digest string `json:"sha256"`
}

func pinCopy(path string, src io.Reader) (*localinput.File, string, error) {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, "", ErrAccess
	}
	h := sha256.New()
	size, e := io.Copy(io.MultiWriter(f, h), src)
	if closed := f.Close(); e != nil || closed != nil {
		return nil, "", ErrAccess
	}
	pin, e := localinput.Open(path)
	if e != nil {
		return nil, "", ErrAccess
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	h.Reset()
	if n, e := io.Copy(h, pin); e != nil || n != size || digest != fmt.Sprintf("%x", h.Sum(nil)) {
		pin.Close()
		return nil, "", ErrAccess
	}
	return pin, digest, nil
}
func mediaExtension(mode, path string) string {
	if !fs.ValidPath(path) || !filepath.IsLocal(path) || strings.ContainsAny(path, "\\:") {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(path))
	if mode == "image" {
		switch ext {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp":
			return ext
		}
	} else if ext == ".wav" {
		return ext
	}
	return ""
}

// Pin every selected input before any bytes can reach the service. The CLI
// receives numbered snapshots and a route-specific config, never a project root.
func Invoke(ctx context.Context, a Approval, pkg portablebridge.Package, in portablebridge.Input, raw []byte) (string, error) {
	var q request
	if tooltask.Decode(raw, &q) != nil || !a.allows(q.Mode) || in.Validate == nil || in.Watch == nil || in.Validate(ctx) != nil {
		return "", ErrAccess
	}
	options, e := q.options()
	if e != nil {
		return "", e
	}
	review, config, source, e := openConfig(a.Tool, a.Source)
	if e != nil {
		return "", e
	}
	defer source.Close()
	if !a.matches(review) {
		return "", ErrAccess
	}
	data, e := serviceConfig(config, q.Mode)
	if e != nil {
		return "", ErrAccess
	}
	tmp, e := os.MkdirTemp("", "project-media-")
	if e != nil {
		return "", ErrAccess
	}
	defer os.RemoveAll(tmp)
	private := filepath.Join(tmp, "config.json")
	settings, _, e := pinCopy(private, bytes.NewReader(data))
	if e != nil {
		return "", e
	}
	defer settings.Close()
	args := []string{"--config", private, q.Mode}
	inputs := make([]snapshot, 0, len(q.Files))
	for i, f := range q.Files {
		ext := mediaExtension(q.Mode, f.Path)
		if ext == "" {
			return "", errors.New("请使用项目相对路径，图片支持 PNG、JPEG、GIF、WebP，音频支持 WAV")
		}
		file, revision, e := in.Access.OpenRead(ctx, in.Version, in.Root, f.Path, f.Version)
		if e != nil {
			return "", portablebridge.ErrAccess
		}
		defer file.Close()
		name := filepath.Join(tmp, fmt.Sprintf("source%d%s", i+1, ext))
		pinned, digest, e := pinCopy(name, file)
		if e != nil {
			return "", e
		}
		defer pinned.Close()
		if file.Size != pinned.Size || ctx.Err() != nil {
			return "", portablebridge.ErrAccess
		}
		f.Version = revision
		inputs = append(inputs, snapshot{fileArg: f, Digest: digest})
		args = append(args, name)
	}
	out, fail, e := pkg.ExecutePublic(ctx, a.Tool.Python, append(args, options...), in.Validate, in.Watch)
	if e != nil {
		return "", e
	}
	var result struct {
		OK      bool
		Sources []struct {
			Ref    string `json:"media_ref"`
			Digest string `json:"sha256"`
		}
		Status, Coverage string
		Error            string
	}
	if json.Unmarshal(out, &result) != nil || fail != nil || !result.OK {
		switch result.Error {
		case "unsupported_image", "invalid_wav", "incomplete_wav", "asr_requires_mono_pcm16_16000":
			return "", errors.New("请核对图片或 PCM WAV 的实际格式，语音转写需单声道 16000 Hz PCM16")
		case "provider_http_401", "provider_http_403":
			return "", errors.New("媒体服务拒绝访问，请主人核对服务授权")
		}
		return "", errors.New("媒体分析未确认，请核对服务、模型、输入格式及超时。请求可能已送达，勿自动重发")
	}
	coverage := "provided_audio_only"
	if q.Mode == "image" {
		coverage = "provided_images_only"
	}
	if result.Coverage != coverage || result.Status == "" || len(result.Sources) != len(inputs) {
		return "", ErrAccess
	}
	for i, s := range result.Sources {
		if s.Ref != "source"+strconv.Itoa(i+1) || s.Digest != inputs[i].Digest {
			return "", ErrAccess
		}
	}
	if e = in.Validate(ctx); e != nil {
		return "", e
	}
	reply, e := json.Marshal(map[string]any{"mode": q.Mode, "inputs": inputs, "result": json.RawMessage(out)})
	return string(reply), e
}
