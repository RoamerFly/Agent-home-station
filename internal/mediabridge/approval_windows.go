// Package mediabridge connects read-only project snapshots to the owner's
// approved media services. The model never supplies service configuration.
package mediabridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/workbench/projectbridge"
)

var ErrAccess = errors.New("请核对媒体理解工具、模型服务配置、素材授权和项目读取权限")
var errConfig = errors.New("请在项目外选择有效的模型服务 JSON，检查服务地址、模型名和密钥格式。地址须使用 HTTPS 或本机回环 HTTP")

type Approval struct {
	Tool       portablebridge.Approval `json:"tool"`
	Source     string                  `json:"source"`
	Config     string                  `json:"config_sha256"`
	Image      bool                    `json:"image"`
	Audio      bool                    `json:"audio"`
	Transcribe bool                    `json:"transcribe"`
}
type Service struct {
	Mode   string `json:"mode"`
	Origin string `json:"origin"`
	Model  string `json:"model"`
}
type Review struct {
	Approval Approval  `json:"approval"`
	Services []Service `json:"services"`
}

var routes = map[string]string{"image": "vision", "audio": "audio_review", "transcribe": "asr"}

func Discover(dir string, c pluginhost.ToolCatalog) (portablebridge.Approval, portablebridge.Package) {
	return portablebridge.Discover(dir, "media-understanding", ">=0.2.6 <0.3.0", c)
}
func (a Approval) allows(mode string) bool {
	return mode == "image" && a.Image || mode == "audio" && a.Audio || mode == "transcribe" && a.Transcribe
}
func (a Approval) Allowed(project string) bool {
	return (a.Image || a.Audio || a.Transcribe) && a.Tool.Descriptor != "" && a.Tool.Python != "" && a.Config != "" && projectbridge.SeparateDirectory(project, a.Source) && projectbridge.SeparateDirectory(project, a.Tool.Directory)
}
func (a Approval) Confirm(tool portablebridge.Approval, project string, read bool) error {
	if a == (Approval{}) {
		return nil
	}
	if !read || !a.Allowed(project) || a.Tool != tool {
		return ErrAccess
	}
	review, e := Inspect(tool, a.Source)
	if e != nil || !a.matches(review) {
		return ErrAccess
	}
	return nil
}
func (a Approval) matches(r Review) bool {
	if a.Source != r.Approval.Source || a.Tool != r.Approval.Tool || a.Config != r.Approval.Config {
		return false
	}
	for mode := range routes {
		if !a.allows(mode) {
			continue
		}
		found := false
		for _, s := range r.Services {
			if s.Mode == mode {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func Inspect(tool portablebridge.Approval, source string) (Review, error) {
	r, _, f, e := openConfig(tool, source)
	if f != nil {
		f.Close()
	}
	return r, e
}
func openConfig(tool portablebridge.Approval, source string) (Review, map[string]any, *localinput.File, error) {
	source = filepath.Clean(source)
	if tool.Descriptor == "" || tool.Python == "" || !filepath.IsAbs(source) || !strings.EqualFold(filepath.Ext(source), ".json") {
		return Review{}, nil, nil, errConfig
	}
	f, e := localinput.Open(source)
	if e != nil {
		return Review{}, nil, nil, errConfig
	}
	bad := func() (Review, map[string]any, *localinput.File, error) {
		f.Close()
		return Review{}, nil, nil, errConfig
	}
	if f.Size > 1<<20 {
		return bad()
	}
	raw, e := io.ReadAll(f)
	if e != nil || !utf8.Valid(raw) {
		return bad()
	}
	v, e := strictjson.Decode(bytes.TrimPrefix(raw, []byte("\ufeff")))
	cfg, ok := v.(map[string]any)
	if e != nil || !ok {
		return bad()
	}
	r := Review{Approval: Approval{Tool: tool, Source: source, Config: fmt.Sprintf("%x", sha256.Sum256(raw))}}
	for _, mode := range []string{"image", "audio", "transcribe"} {
		route := routes[mode]
		value, exists := cfg[route+"_endpoint"]
		if !exists || value == "" {
			continue
		}
		address, _ := value.(string)
		u, e := url.Parse(address)
		if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.ContainsAny(address, "\\ \t\r\n") || u.Port() == "0" ||
			!(strings.HasPrefix(address, "https://") || strings.HasPrefix(address, "http://") && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")) {
			return bad()
		}
		model, _ := cfg[route+"_model"].(string)
		if strings.TrimSpace(model) == "" || utf8.RuneCountInString(model) > 128 || strings.ContainsAny(model, "\x00\r\n") {
			return bad()
		}
		if key, exists := cfg[route+"_key"]; exists {
			text, ok := key.(string)
			if !ok || strings.IndexFunc(text, func(c rune) bool { return c < 32 || c > 126 }) >= 0 {
				return bad()
			}
		}
		// Paths and query strings can contain credentials. The digest binds them
		// without copying them into the browser, approval record or tool schema.
		r.Services = append(r.Services, Service{Mode: mode, Origin: u.Scheme + "://" + u.Host, Model: model})
	}
	if len(r.Services) == 0 {
		return bad()
	}
	return r, cfg, f, nil
}

// Only the selected operation's credential may reach the child process.
func serviceConfig(cfg map[string]any, mode string) ([]byte, error) {
	route := routes[mode]
	out := map[string]any{}
	fields := []string{route + "_endpoint", route + "_model", route + "_key"}
	switch mode {
	case "image":
		fields = append(fields, "vision_backend", "max_tokens", "thinking", "reasoning_effort")
	case "audio":
		fields = append(fields, "max_tokens")
	case "transcribe":
		fields = append(fields, "asr_backend", "asr_format")
	default:
		return nil, ErrAccess
	}
	for _, k := range fields {
		if v, ok := cfg[k]; ok {
			out[k] = v
		}
	}
	return json.Marshal(out)
}
