// Package asrbridge binds audio.cpp to owner-selected speech resources.
// Project inputs and new outputs are authorized by the calling application.
package asrbridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/workbench/projectbridge"
)

var ErrAccess = errors.New("请核对 audio.cpp 工具、引擎和语音模型，资源变更后需重新授权")

type Approval struct {
	Phonemizer     string                  `json:"phonemizer,omitempty"`
	PhonemizerHash string                  `json:"phonemizer_sha256,omitempty"`
	Tool           portablebridge.Approval `json:"tool"`
	Source         string                  `json:"source"`
	Config         string                  `json:"config_sha256"`
	Engine         string                  `json:"engine"`
	EngineHash     string                  `json:"engine_sha256"`
	Model          string                  `json:"model"`
	ModelHash      string                  `json:"model_sha256"`
}

func (a Approval) Allowed(project string) bool {
	if a.Tool.Descriptor == "" || a.EngineHash == "" || a.ModelHash == "" {
		return false
	}
	if a.Phonemizer != "" && (a.PhonemizerHash == "" || !projectbridge.SeparateDirectory(project, a.Phonemizer)) {
		return false
	}
	for _, path := range []string{a.Source, a.Tool.Directory, a.Engine, a.Model} {
		if !projectbridge.SeparateDirectory(project, path) {
			return false
		}
	}
	return true
}
func Discover(dir string, catalog pluginhost.ToolCatalog) (portablebridge.Approval, portablebridge.Package) {
	return portablebridge.DiscoverNative(dir, "audio-cpp", ">=0.1.3 <0.2.0", catalog)
}

type resources struct {
	Engine     string `json:"engine"`
	Models     string `json:"models"`
	Model      string `json:"asr_model"`
	TTS        string `json:"tts_model"`
	Phonemizer string `json:"phonemizer"`
}

func resolve(root, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}

type pins []*localinput.File

func (p pins) close() {
	for _, f := range p {
		f.Close()
	}
}
func (p *pins) open(path string) (*localinput.File, error) {
	f, e := localinput.Open(path)
	if e != nil {
		return nil, ErrAccess
	}
	*p = append(*p, f)
	return f, nil
}
func (p *pins) hash(ctx context.Context, path string) (string, error) {
	f, e := p.open(path)
	if e != nil {
		return "", e
	}
	h := sha256.New()
	for ctx.Err() == nil {
		_, err := io.CopyN(h, f, 4<<20)
		if err == io.EOF {
			return fmt.Sprintf("%x", h.Sum(nil)), nil
		}
		if err != nil {
			return "", ErrAccess
		}
	}
	return "", ctx.Err()
}
func Inspect(ctx context.Context, tool portablebridge.Approval, source string) (Approval, error) {
	var files pins
	defer files.close()
	return files.inspect(ctx, tool, source)
}
func InspectSpeech(ctx context.Context, tool portablebridge.Approval, source string) (Approval, error) {
	var files pins
	defer files.close()
	return files.inspectAudio(ctx, tool, source, true)
}
func (p *pins) inspect(ctx context.Context, tool portablebridge.Approval, source string) (Approval, error) {
	return p.inspectAudio(ctx, tool, source, false)
}
func (p *pins) inspectAudio(ctx context.Context, tool portablebridge.Approval, source string, synthesis bool) (Approval, error) {
	var a Approval
	if source == "" {
		source = tool.Directory
	}
	root := filepath.Clean(source)
	if tool.Descriptor == "" || !filepath.IsAbs(root) || strings.HasPrefix(root, `\\`) {
		return a, ErrAccess
	}
	a.Source, a.Tool = root, tool
	cfg := resources{Engine: "runtime/engine", Models: "models", Phonemizer: "runtime/phonemizer"}
	if strings.EqualFold(filepath.Ext(root), ".json") {
		f, e := p.open(root)
		if e != nil || f.Size > 1<<20 {
			return Approval{}, ErrAccess
		}
		raw, e := io.ReadAll(f)
		if e != nil {
			return Approval{}, ErrAccess
		}
		a.Config = fmt.Sprintf("%x", sha256.Sum256(raw))
		raw = bytes.TrimPrefix(raw, []byte("\ufeff"))
		if _, e = strictjson.Decode(raw); e != nil || strictjson.DecodeKnownFields(raw, &cfg) != nil {
			return Approval{}, errors.New("audio.json 配置格式无效")
		}
		root = filepath.Dir(root)
	}
	a.Engine = resolve(root, cfg.Engine)
	models := resolve(root, cfg.Models)
	if strings.HasPrefix(a.Engine, `\\`) || strings.HasPrefix(models, `\\`) {
		return Approval{}, ErrAccess
	}
	prefix, field := "sensevoice-", "asr_model"
	if synthesis {
		prefix, field, cfg.Model = "kokoro-", "tts_model", cfg.TTS
		a.Phonemizer = resolve(root, cfg.Phonemizer)
		digest, err := p.phonemizerDigest(ctx, a.Phonemizer)
		if err != nil {
			return Approval{}, err
		}
		a.PhonemizerHash = digest
	}
	if cfg.Model != "" {
		a.Model = resolve(models, cfg.Model)
	} else {
		err := filepath.WalkDir(models, func(path string, d fs.DirEntry, e error) error {
			if e != nil || ctx.Err() != nil {
				return ErrAccess
			}
			if d.Type().IsRegular() && strings.HasPrefix(strings.ToLower(d.Name()), prefix) && strings.EqualFold(filepath.Ext(path), ".gguf") {
				if a.Model != "" {
					return fmt.Errorf("找到多个匹配的模型，请在 audio.json 用 %s 指定一个", field)
				}
				a.Model = path
			}
			return nil
		})
		if err != nil {
			return Approval{}, err
		}
	}
	if !strings.EqualFold(filepath.Ext(a.Model), ".gguf") {
		return Approval{}, fmt.Errorf("未找到语音模型，请核对 models 或 audio.json 的 %s", field)
	}
	var err error
	if a.ModelHash, err = p.hash(ctx, a.Model); err != nil {
		return Approval{}, ErrAccess
	}
	engine := sha256.New()
	add := func(rel string) error {
		digest, e := p.hash(ctx, filepath.Join(a.Engine, rel))
		if e != nil {
			return ErrAccess
		}
		fmt.Fprintf(engine, "%s\x00%s\n", rel, digest)
		return nil
	}
	if add("audiocpp_cli.exe") != nil {
		return Approval{}, errors.New("请检查引擎目录中的 audiocpp_cli.exe")
	}
	entries, e := os.ReadDir(a.Engine)
	if e != nil {
		return Approval{}, ErrAccess
	}
	for _, entry := range entries {
		if strings.EqualFold(filepath.Ext(entry.Name()), ".dll") && add(entry.Name()) != nil {
			return Approval{}, ErrAccess
		}
		if strings.EqualFold(entry.Name(), "model_specs") {
			err = filepath.WalkDir(filepath.Join(a.Engine, entry.Name()), func(path string, d fs.DirEntry, e error) error {
				if e != nil || d.Type()&fs.ModeSymlink != 0 {
					return ErrAccess
				}
				if d.IsDir() {
					return nil
				}
				name, e := filepath.Rel(a.Engine, path)
				if e != nil {
					return ErrAccess
				}
				return add(name)
			})
			if err != nil {
				return Approval{}, ErrAccess
			}
		}
	}
	a.EngineHash = fmt.Sprintf("%x", engine.Sum(nil))
	return a, nil
}
