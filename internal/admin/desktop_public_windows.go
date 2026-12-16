package admin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/publicbridge"
)

// Public requests are authorized separately from every workspace and project.
type desktopPublicGrant struct {
	ID, Pin string
	Since   time.Time
	Readers publicbridge.Readers
}

func (p *desktopProjects) publicFile() string { return filepath.Join(p.m.dir, "desktop-public.bin") }

// Callers hold p.mu.
func (p *desktopProjects) publicGrants() (map[string]desktopPublicGrant, error) {
	grants := make(map[string]desktopPublicGrant)
	path := p.publicFile()
	data, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return grants, nil
	}
	if e == nil {
		data, e = p.m.bridge.protect(path, data, false)
	}
	if e != nil || json.Unmarshal(data, &grants) != nil || grants == nil {
		return nil, errors.New("无法读取本账号的公开联网授权")
	}
	return grants, nil
}
func (p *desktopProjects) publicAction(ctx context.Context, q desktopApproval) (any, error) {
	grants, e := p.publicGrants()
	if e != nil {
		return nil, e
	}
	old := grants[q.Thread]
	switch q.Action {
	case "public-revoke":
		if old.ID == "" || old.ID != q.Previous {
			return nil, publicbridge.ErrAccess
		}
		delete(grants, q.Thread)
	case "public-status", "public-grant":
		login, loginErr := p.login(ctx)
		pol := p.policy(login)
		current, _ := publicbridge.Discover(p.tools)
		pin := p.binding(pol.Pin)
		warning := ""
		switch {
		case loginErr != nil:
			warning = "请先登录本账号微信。"
		case len(pol.PublicOwners) == 0:
			warning = "请先保存角色引擎、私聊回复范围、可信用户和高权限会话。"
		case !current.Matches(current):
			warning = "请在 publictools 安装网络搜索或分享读取工具。"
		case pol.Running:
			warning = "新增授权前请暂停 Agent，再检查联网权限。"
		}
		if q.Action == "public-status" {
			rows := make(map[string]any)
			for thread, g := range grants {
				rows[thread] = map[string]any{"id": g.ID, "web": g.Readers.Web.Descriptor != "", "share": g.Readers.Share.Descriptor != "", "active": loginErr == nil && g.Pin == pin && slices.Contains(pol.PublicOwners, thread) && g.Readers.Matches(current)}
			}
			return map[string]any{"owners": pol.PublicOwners, "source": pol.AI.Source, "pin": pol.Pin, "readers": current, "grants": rows, "warning": warning}, nil
		}
		if warning != "" || pol.Pin == "" || pol.Pin != q.Pin || old.ID != "" || q.Previous != "" || !slices.Contains(pol.PublicOwners, q.Thread) || !q.Readers.Matches(current) {
			return nil, publicbridge.ErrAccess
		}
		if pol.AI.Source == "station" && p.m.bridge.verify(ctx, p.m.dir, pol.AI) != nil {
			return nil, errStationChanged
		}
		grants[q.Thread] = desktopPublicGrant{ID: rand.Text(), Pin: pin, Since: time.Now().UTC(), Readers: q.Readers}
	default:
		return nil, publicbridge.ErrAccess
	}
	path := p.publicFile()
	data, e := json.Marshal(grants)
	if e == nil {
		data, e = p.m.bridge.protect(path, data, true)
	}
	if e != nil || writePrivate(path, data) != nil {
		return nil, errors.New("无法保存公开联网授权")
	}
	return true, nil
}

func (s *projectSession) publicTools() []mcptools.Tool {
	if s.public.ID == "" {
		return nil
	}
	current, e := publicbridge.Discover(s.host.tools)
	if e != nil || !s.public.Readers.Matches(current) {
		return nil
	}
	tools := s.public.Readers.Tools()
	for i := range tools {
		tools[i].Name = "desktop_" + tools[i].Name
	}
	return tools
}
func (s *projectSession) callPublic(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if s.public.ID == "" || !desktopReader(name) {
		return "", publicbridge.ErrAccess
	}
	check := func(ctx context.Context) error {
		if e := s.checkLogin(ctx); e != nil {
			return e
		}
		current, e := publicbridge.Discover(s.host.tools)
		if e != nil || !s.public.Readers.Matches(current) {
			return publicbridge.ErrAccess
		}
		return nil
	}
	op := publicbridge.Web
	if name == privateShareTool {
		op = publicbridge.Share
	}
	return s.public.Readers.Invoke(ctx, s.host.tools, op, args, check, s.ValidateGenerationSources)
}
