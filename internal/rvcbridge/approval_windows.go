// Package rvcbridge authorizes local conversion and separation independently.
// Only the owner sees program locations. Chat tools take relative project paths.
package rvcbridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/rvcregistry"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbench/projectbridge"
	"wechat-bot/internal/workspacefs"
)

var ErrAccess = errors.New("请核对 RVC 程序、已选声线或分离模型，以及项目读取和新建文件权限")

type Choice struct {
	Mode    string `json:"mode"`
	ID      string `json:"id"`
	Version string `json:"version"`
	Engine  string `json:"engine_sha256"`
	Indexed bool   `json:"has_index"`
	Speaker int    `json:"speaker_id"`
}

// Preserve comparability of persisted grants while encoding the selection as a JSON array.
type Selection string

func Select(items []Choice) Selection {
	if len(items) == 0 {
		return ""
	}
	raw, _ := json.Marshal(items)
	return Selection(raw)
}
func (s Selection) Items() []Choice {
	var items []Choice
	if s != "" {
		_ = json.Unmarshal([]byte(s), &items)
	}
	return items
}
func (s Selection) MarshalJSON() ([]byte, error) {
	if s == "" {
		return []byte("[]"), nil
	}
	return []byte(s), nil
}
func (s *Selection) UnmarshalJSON(b []byte) error {
	var items []Choice
	if e := tooltask.Decode(b, &items); e != nil {
		return e
	}
	*s = Select(items)
	return nil
}

type Approval struct {
	Tool     portablebridge.Approval `json:"tool"`
	Source   string                  `json:"source"`
	Config   string                  `json:"config_sha256"`
	Python   string                  `json:"python_sha256"`
	Selected Selection               `json:"selected,omitempty"`
}
type Review struct {
	Approval    Approval `json:"approval"`
	Choices     []Choice `json:"choices"`
	Python      string   `json:"python"`
	Project     string   `json:"project"`
	Separation  string   `json:"separation"`
	Unavailable []string `json:"unavailable,omitempty"`
}

func Discover(dir string, c pluginhost.ToolCatalog) (portablebridge.Approval, portablebridge.Package) {
	return portablebridge.DiscoverNative(dir, "rvc", ">=0.1.3 <0.2.0", c)
}

type pins []*localinput.File

func (p *pins) close() {
	for _, f := range *p {
		f.Close()
	}
}
func (p *pins) pin(path string) error {
	f, e := localinput.Open(path)
	if e != nil {
		return ErrAccess
	}
	*p = append(*p, f)
	return nil
}
func (p *pins) hash(path string) (string, error) {
	if e := p.pin(path); e != nil {
		return "", e
	}
	return rvcregistry.FileHash(path)
}
func (p *pins) load(tool portablebridge.Approval, path string) (Approval, rvcregistry.Settings, error) {
	var empty rvcregistry.Settings
	path = filepath.Clean(path)
	if tool.Descriptor == "" || !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".json") || p.pin(path) != nil {
		return Approval{}, empty, ErrAccess
	}
	c, b, e := rvcregistry.Load(path)
	if e != nil {
		return Approval{}, empty, e
	}
	py, e := p.hash(c.Python)
	if e != nil {
		return Approval{}, empty, e
	}
	return Approval{Tool: tool, Source: path, Config: fmt.Sprintf("%x", sha256.Sum256(b)), Python: py}, c, nil
}
func validModel(name string) bool {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.HasPrefix(name, "-") || strings.ContainsAny(name, ":/\\") {
		return false
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pth", ".pt", ".onnx", ".ckpt", ".th", ".safetensors", ".bin":
		return true
	}
	return false
}
func (p *pins) choice(c rvcregistry.Settings, mode, id string) (Choice, error) {
	item := Choice{Mode: mode, ID: id}
	var e error
	if mode == "separate" && c.Separation != "" && validModel(id) {
		item.Engine, e = p.hash(filepath.Join(c.Project, "tools", "pymss", "cli.py"))
		if e != nil {
			return Choice{}, e
		}
		item.Version, e = p.hash(filepath.Join(c.Separation, id))
		return item, e
	}
	if mode == "convert" {
		for _, v := range c.Profiles {
			if v.ID != id {
				continue
			}
			item.Engine, e = p.hash(filepath.Join(c.Project, "infer", "cli.py"))
			if e != nil || p.pin(v.Model) != nil || v.Index != "" && p.pin(v.Index) != nil {
				return Choice{}, ErrAccess
			}
			item.Indexed = v.Index != ""
			item.Speaker = v.Speaker
			item.Version, e = v.Version()
			return item, e
		}
	}
	return Choice{}, ErrAccess
}
func Inspect(ctx context.Context, tool portablebridge.Approval, source string) (Review, error) {
	var p pins
	defer p.close()
	a, c, e := p.load(tool, source)
	if e != nil {
		return Review{}, e
	}
	out := Review{Approval: a, Project: c.Project, Python: c.Python, Separation: c.Separation}
	add := func(mode, id string) {
		var files pins
		defer files.close()
		item, e := files.choice(c, mode, id)
		if e != nil {
			out.Unavailable = append(out.Unavailable, id)
			return
		}
		out.Choices = append(out.Choices, item)
	}
	for _, v := range c.Profiles {
		if ctx.Err() != nil {
			return Review{}, ctx.Err()
		}
		add("convert", v.ID)
	}
	if c.Separation != "" {
		root, e := workspacefs.OpenPath(c.Separation)
		if e != nil {
			out.Unavailable = append(out.Unavailable, "分离模型目录")
		} else {
			defer root.Close()
			entries, e := os.ReadDir(c.Separation)
			if e != nil {
				out.Unavailable = append(out.Unavailable, "分离模型目录")
			}
			for _, entry := range entries {
				if ctx.Err() != nil {
					return Review{}, ctx.Err()
				}
				if !entry.IsDir() && validModel(entry.Name()) {
					add("separate", entry.Name())
				}
			}
		}
	}
	if len(out.Choices) == 0 {
		return Review{}, errors.New("未找到可核对的 RVC 声线或分离模型，请检查工程、索引和已下载的模型")
	}
	return out, nil
}
func (a Approval) Allowed(dir string) bool {
	return a.Tool.Descriptor != "" && a.Selected != "" && a.Config != "" && a.Python != "" && projectbridge.SeparateDirectory(dir, a.Source) && projectbridge.SeparateDirectory(dir, a.Source+".jobs") && projectbridge.SeparateDirectory(dir, a.Tool.Directory)
}
func (p *pins) approved(a Approval, project string) (rvcregistry.Settings, error) {
	if !a.Allowed(project) {
		return rvcregistry.Settings{}, ErrAccess
	}
	cur, c, e := p.load(a.Tool, a.Source)
	cur.Selected = a.Selected
	if e != nil || cur != a {
		return rvcregistry.Settings{}, ErrAccess
	}
	for _, path := range []string{c.Project, c.Python, c.Separation} {
		if path != "" && !projectbridge.SeparateDirectory(project, path) {
			return rvcregistry.Settings{}, ErrAccess
		}
	}
	for _, v := range c.Profiles {
		if !projectbridge.SeparateDirectory(project, v.Model) || v.Index != "" && !projectbridge.SeparateDirectory(project, v.Index) {
			return rvcregistry.Settings{}, ErrAccess
		}
	}
	return c, nil
}
func (a Approval) Confirm(tool portablebridge.Approval, project string, readCreate bool, verifyResources bool) error {
	if a == (Approval{}) {
		return nil
	}
	if !readCreate || a.Tool != tool {
		return ErrAccess
	}
	var p pins
	defer p.close()
	c, e := p.approved(a, project)
	if e != nil {
		return e
	}
	items := a.Selected.Items()
	if len(items) == 0 {
		return ErrAccess
	}
	if !verifyResources {
		return nil
	}
	seen := map[string]bool{}
	for _, item := range items {
		key := item.Mode + ":" + item.ID
		if seen[key] {
			return ErrAccess
		}
		seen[key] = true
		actual, e := p.choice(c, item.Mode, item.ID)
		if e != nil || actual != item {
			return ErrAccess
		}
	}
	return nil
}
