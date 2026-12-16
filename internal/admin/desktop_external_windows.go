package admin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"wechat-bot/internal/externalbridge"
	"wechat-bot/internal/workbench/projectbridge"
)

type desktopExternalGrant struct {
	ID, Pin  string
	Since    time.Time
	Approved externalbridge.Grant
}
type desktopExternalReview struct {
	id, pin, thread string
	info            externalbridge.Review
}

var errExternalProject = errors.New("请把外部工具登记文件保存在授权项目外，避免项目工具接触密钥")

func (p *desktopProjects) externalFile() string {
	return filepath.Join(p.m.dir, "desktop-external.bin")
}
func (p *desktopProjects) externalGrants() (map[string]desktopExternalGrant, error) {
	grants := map[string]desktopExternalGrant{}
	if p.readComfy(p.externalFile(), &grants) != nil || grants == nil {
		return nil, errors.New("无法读取本账号的外部工具授权")
	}
	return grants, nil
}
func (p *desktopProjects) externalAction(ctx context.Context, q desktopApproval) (any, error) {
	grants, e := p.externalGrants()
	if e != nil {
		return nil, e
	}
	old := grants[q.Thread]
	save := func() (any, error) {
		if p.writeComfy(p.externalFile(), grants) != nil {
			return nil, errors.New("无法保存本账号的外部工具授权")
		}
		return true, nil
	}
	if q.Action == "external-revoke" {
		if old.ID == "" || old.ID != q.Previous {
			return nil, externalbridge.ErrAccess
		}
		delete(grants, q.Thread)
		return save()
	}
	login, e := p.login(ctx)
	pol := p.policy(login)
	pin := p.binding(pol.Pin)
	can := func(thread string) bool {
		return e == nil && pol.Pin != "" && slices.Contains(pol.PublicOwners, thread)
	}
	if q.Action == "external-status" {
		rows := map[string]any{}
		for thread, g := range grants {
			labels := []string{}
			for _, v := range g.Approved.Entries {
				labels = append(labels, v.ID)
			}
			rows[thread] = map[string]any{"id": g.ID, "labels": labels, "active": can(thread) && pin == g.Pin && g.Approved.Check(p.tools) == nil}
		}
		warning := ""
		switch {
		case e != nil:
			warning = "请先登录本账号微信。"
		case len(pol.PublicOwners) == 0:
			warning = "请先保存角色引擎、私聊回复范围、可信用户和高权限会话。"
		case pol.Running:
			warning = "新增授权前请暂停 Agent。"
		}
		return map[string]any{"grants": rows, "pin": pol.Pin, "source": pol.AI.Source, "owners": pol.PublicOwners, "warning": warning}, nil
	}
	if !can(q.Thread) || q.Pin != pol.Pin || pol.Running || old.ID != "" || q.Previous != "" || ctx.Err() != nil {
		return nil, externalbridge.ErrAccess
	}
	var info externalbridge.Review
	switch q.Action {
	case "external-inspect":
		info, e = externalbridge.Inspect(p.tools, q.Directory)
		if e != nil {
			return nil, e
		}
	case "external-grant":
		r := p.review
		if r == nil || r.pin != pin || r.thread != q.Thread || r.id != q.Stamp {
			return nil, externalbridge.ErrAccess
		}
		a, e := r.info.Select(q.Selected)
		if e != nil || a.Check(p.tools) != nil {
			return nil, externalbridge.ErrAccess
		}
		if pol.AI.Source == "station" && p.m.bridge.verify(ctx, p.m.dir, pol.AI) != nil {
			return nil, errStationChanged
		}
		if now, e := p.login(ctx); e != nil || now != login || ctx.Err() != nil {
			return nil, errAccountChanged
		}
		g, e := p.load()
		if e != nil || g.ID != "" && !projectbridge.SeparateDirectory(g.Directory, a.File) {
			return nil, errExternalProject
		}
		grants[q.Thread] = desktopExternalGrant{ID: rand.Text(), Pin: pin, Since: time.Now().UTC(), Approved: a}
		p.review = nil
		return save()
	default:
		return nil, externalbridge.ErrAccess
	}
	p.review = &desktopExternalReview{id: rand.Text(), pin: pin, thread: q.Thread, info: info}
	return map[string]any{"stamp": p.review.id, "info": info}, nil
}

// The MCP service may be slow. Do not hold the manager or approval lock
// while it is contacted. Recheck the original selection on both sides.
func (p *desktopProjects) externalPage(ctx context.Context, q desktopApproval) (any, error) {
	p.mu.Lock()
	r := p.review
	p.mu.Unlock()
	if r == nil || q.Thread != r.thread || r.id != q.Stamp {
		return nil, externalbridge.ErrAccess
	}
	check := func(c context.Context) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		login, e := p.login(c)
		if e != nil {
			return e
		}
		pol := p.policy(login)
		if p.review != r || pol.Running || pol.Pin != q.Pin || r.pin != p.binding(pol.Pin) || !slices.Contains(pol.PublicOwners, q.Thread) {
			return externalbridge.ErrAccess
		}
		return c.Err()
	}
	if e := check(ctx); e != nil {
		return nil, e
	}
	info, e := r.info.Page(ctx, p.tools, q.Server, check)
	if e != nil {
		return nil, e
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.review != r || ctx.Err() != nil {
		return nil, externalbridge.ErrAccess
	}
	p.review = &desktopExternalReview{id: rand.Text(), pin: r.pin, thread: q.Thread, info: info}
	return map[string]any{"stamp": p.review.id, "info": info}, nil
}

func (s *projectSession) callExternal(ctx context.Context, args json.RawMessage) (string, error) {
	g, p := s.external, s.host
	if g.ID == "" || s.checkLogin(ctx) != nil {
		return "", externalbridge.ErrAccess
	}
	s.ordinal++
	key := agentID(g.Pin, s.trace.Thread, s.trace.TraceID, strconv.Itoa(s.ordinal))
	path := filepath.Join(p.m.dir, "external-jobs-"+agentID(g.Pin, s.trace.Thread)+".bin")
	return g.Approved.Invoke(ctx, p.tools, key, args, externalbridge.PrivateLedger(path), s.checkLogin, s.ValidateGenerationSources)
}
