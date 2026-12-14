package assistant

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"wechat-bot/internal/externalbridge"
)

// Retain approved catalog pages on the host. The webview returns only the
// current review token and IDs, never paths or schemas for a tool call.
type externalReview struct {
	id, scope string
	info      externalbridge.Review
}

func (s *Store) externalAction(ctx context.Context, lib chatLibrary, q publicRequest, page chatPage) (any, error) {
	previous := s.externalReview.Load()
	var info externalbridge.Review
	var e error
	if q.Action == "external-inspect" {
		info, e = externalbridge.Inspect(s.ProjectTools, q.Config)
		if e != nil {
			return nil, e
		}
		if q.Project != "" {
			// s.chat has already checked the account, project and model identity.
			var live projectGrant
			if s.record(projectRecord, &live, nil) != nil || live.ID != q.Project {
				return nil, errProjectChanged
			}
			if rel, err := filepath.Rel(live.Directory, info.File); err == nil && filepath.IsLocal(rel) {
				return nil, errors.New("登记文件须放在授权项目外，避免密钥被项目工具读取")
			}
		}
	} else {
		if previous == nil || previous.id != q.Review || previous.scope != page.Scope {
			return nil, externalbridge.ErrAccess
		}
		info = previous.info
		if q.Action == "external-grant" {
			approved, e := info.Select(q.Selected)
			if e != nil || ctx.Err() != nil || approved.Check(s.ProjectTools) != nil || !s.externalReview.CompareAndSwap(previous, nil) {
				return nil, externalbridge.ErrAccess
			}
			g := &publicGrant{id: rand.Text(), base: page.Scope, external: &approved}
			g.scope = fmt.Sprintf("%x", sha256.Sum256([]byte(g.base+":external:"+g.id)))
			s.public.Store(g)
			return map[string]string{"public": g.id}, nil
		}
		check := func(c context.Context) error {
			cfg, e := s.read()
			if c.Err() != nil || e != nil || cfg.Revision != q.Revision || !lib.ChatAccount(q.Account, q.Login) || s.externalReview.Load() != previous {
				return errChatChanged
			}
			return nil
		}
		info, e = info.Page(ctx, s.ProjectTools, q.Server, check)
		if e != nil {
			return nil, e
		}
	}
	next := &externalReview{id: rand.Text(), scope: page.Scope, info: info}
	if ctx.Err() != nil || !s.externalReview.CompareAndSwap(previous, next) {
		return nil, externalbridge.ErrAccess
	}
	return map[string]any{"review": next.id, "info": info}, nil
}

func (s *Store) externalLedger(scope string) externalbridge.Ledger {
	return func(update func(*[]externalbridge.Record) error) ([]externalbridge.Record, error) {
		var rows []externalbridge.Record
		var change func() error
		if update != nil {
			change = func() error { return update(&rows) }
		}
		e := s.record("external-"+scope+".bin", &rows, change)
		return rows, e
	}
}
