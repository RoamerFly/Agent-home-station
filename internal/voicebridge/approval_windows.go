// Package voicebridge connects a project to explicitly approved local GPT-SoVITS voices.
package voicebridge

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/voiceregistry"
	"wechat-bot/internal/workbench/projectbridge"
	"wechat-bot/internal/workspacefs"
)

var ErrAccess = errors.New("请核对已登记的本机声线、工具版本、项目路径和新建文件权限")

type Approval struct {
	Tool   portablebridge.Approval `json:"tool"`
	Source string                  `json:"source"`
	Config string                  `json:"config_sha256"`
	Python string                  `json:"python_sha256"`
	// Registration IDs use a restricted alphabet that excludes commas.
	IDs string `json:"voice_ids"`
}
type Review struct {
	Approval Approval                `json:"approval"`
	Voices   []voiceregistry.Profile `json:"voices"`
	Device   string                  `json:"device"`
	Project  string                  `json:"project"`
	Runner   string                  `json:"runner"`
	Python   string                  `json:"python"`
}

func Discover(dir string, c pluginhost.ToolCatalog) (portablebridge.Approval, portablebridge.Package) {
	return portablebridge.DiscoverNative(dir, "station-speech", ">=0.1.3 <0.2.0", c)
}

type pins []*localinput.File

func (p *pins) close() {
	for _, f := range *p {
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

func (p *pins) load(tool portablebridge.Approval, path string) (Approval, voiceregistry.Registration, error) {
	var none voiceregistry.Registration
	path = filepath.Clean(path)
	if tool.Descriptor == "" || !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".json") {
		return Approval{}, none, ErrAccess
	}
	if _, e := p.open(path); e != nil {
		return Approval{}, none, ErrAccess
	}
	r, raw, e := voiceregistry.Load(path, false)
	if e != nil {
		return Approval{}, none, e
	}
	python, e := p.open(r.Python)
	if e != nil {
		return Approval{}, none, ErrAccess
	}
	hash := sha256.New()
	if n, e := io.Copy(hash, python); e != nil || n == 0 || n != python.Size {
		return Approval{}, none, ErrAccess
	}
	return Approval{Tool: tool, Source: path, Config: fmt.Sprintf("%x", sha256.Sum256(raw)), Python: fmt.Sprintf("%x", hash.Sum(nil))}, r, nil
}
func Inspect(ctx context.Context, tool portablebridge.Approval, source string) (Review, error) {
	var p pins
	defer p.close()
	a, r, e := p.load(tool, source)
	if e != nil {
		return Review{}, e
	}
	if e = r.Verify(a.Source, false, ""); e != nil {
		return Review{}, e
	}
	if ctx.Err() != nil {
		return Review{}, ctx.Err()
	}
	out := Review{Approval: a, Project: r.Project, Device: r.Device, Python: r.Python, Runner: r.Runner}
	for _, v := range r.Voices {
		out.Voices = append(out.Voices, v.View())
	}
	return out, nil
}
func (a Approval) Allowed(dir string) bool {
	return a.IDs != "" && a.Config != "" && a.Python != "" && a.Tool.Descriptor != "" && projectbridge.SeparateDirectory(dir, a.Source) && projectbridge.SeparateDirectory(dir, a.Source+".jobs") && projectbridge.SeparateDirectory(dir, a.Tool.Directory)
}
func (p *pins) approved(a Approval, project string) ([]voiceregistry.Voice, error) {
	current, r, e := p.load(a.Tool, a.Source)
	current.IDs = a.IDs
	if e != nil || a != current || !a.Allowed(project) {
		return nil, ErrAccess
	}
	for _, dir := range []string{r.Project, r.BaseModels, r.Packages, r.Media, r.NLTKData} {
		if dir == "" {
			continue
		}
		if !projectbridge.SeparateDirectory(project, dir) {
			return nil, ErrAccess
		}
		root, err := workspacefs.OpenPath(dir)
		if err != nil {
			return nil, ErrAccess
		}
		root.Close()
	}
	for _, path := range []string{r.Python, r.Runner} {
		if !projectbridge.SeparateDirectory(project, path) {
			return nil, ErrAccess
		}
	}
	if _, e = p.open(r.Runner); e != nil {
		return nil, e
	}
	var selected []voiceregistry.Voice
	for _, v := range r.Voices {
		if !strings.Contains(","+a.IDs+",", ","+v.ID+",") {
			continue
		}
		for _, path := range []string{v.GPT, v.SoVITS, v.Reference, v.Prompt} {
			if !projectbridge.SeparateDirectory(project, path) {
				return nil, ErrAccess
			}
		}
		selected = append(selected, v)
	}
	if len(selected) == 0 || len(selected) != strings.Count(a.IDs, ",")+1 {
		return nil, ErrAccess
	}
	return selected, nil
}
func (a Approval) Confirm(tool portablebridge.Approval, project string, create bool) error {
	if a == (Approval{}) {
		return nil
	}
	if !create || a.Tool != tool {
		return ErrAccess
	}
	var p pins
	defer p.close()
	_, e := p.approved(a, project)
	return e
}
