package bilidesktop

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"

	"wechat-bot/internal/workbench/biliplatform"
)

// The checkpoint is encrypted just like the catalogue. Only the cursor and
// counts cross the UI boundary until every page has been verified.
type catalogStep struct {
	Login, Cursor string
	Base          int64
	Catalog       biliplatform.VideoCatalog
	Failed        int
	Covers        map[string]bool
	Works         []work `json:"-"`
}

func (s catalogStep) progress() map[string]any {
	return map[string]any{"cursor": s.Cursor, "read": len(s.Catalog.Items), "total": s.Catalog.Total}
}

func (l *Library) pendingCatalog(ctx context.Context, db *sql.DB, a account, base int64) (catalogStep, error) {
	var s catalogStep
	_, err := l.cache(ctx, db, a.MID, "works-pending", "", &s, false)
	if err != nil || s.Login != a.Revision || s.Base != base || s.Covers == nil {
		return catalogStep{}, err
	}
	return s, nil
}

// The sync lock covers a single manual page or one complete automation run.
// An earlier window cannot advance a newer scan or publish over a new list.
func (l *Library) refreshCatalog(ctx context.Context, db *sql.DB, a account, base int64, cursor string) (catalogStep, error) {
	s := catalogStep{Login: a.Revision, Base: base, Covers: map[string]bool{}}
	if cursor != "" && cursor != "start" {
		prior, err := l.pendingCatalog(ctx, db, a, base)
		if err != nil {
			return catalogStep{}, err
		}
		if prior.Cursor != cursor {
			return catalogStep{}, errors.New("同步进度已变化，请重新查看作品列表")
		}
		s = prior
	}
	err := l.refresh(ctx, a, func(get biliplatform.Get, nav map[string]any) error {
		for {
			first := len(s.Catalog.Items)
			done, err := s.Catalog.Next(ctx, get, a.MID, nav)
			if err != nil {
				return err
			}
			page := make([]work, 0, len(s.Catalog.Items)-first)
			for _, item := range s.Catalog.Items[first:] {
				page = append(page, work{WorkItem: item, source: s.Catalog.Known[item.ID].Cover})
			}
			s.Failed += l.syncCovers(ctx, db, a.MID, page)
			if err := ctx.Err(); err != nil {
				return err
			}
			for _, item := range page {
				if item.HasCover {
					s.Covers[item.ID] = true
				}
			}
			if done {
				break
			}
			if cursor != "" {
				s.Cursor = rand.Text()
				_, err = l.cache(ctx, db, a.MID, "works-pending", "", s, true)
				return err
			}
		}
		s.Works = make([]work, 0, len(s.Catalog.Items))
		for _, item := range s.Catalog.Items {
			s.Works = append(s.Works, work{WorkItem: item, AID: s.Catalog.Known[item.ID].AID, HasCover: s.Covers[item.ID]})
		}
		checked, err := l.cache(ctx, db, a.MID, "works", "", s.Works, true)
		if err != nil {
			return err
		}
		s.Base, s.Cursor = checked, ""
		// A stale checkpoint is also rejected by its base revision if cleanup fails.
		_, _ = db.ExecContext(ctx, `DELETE FROM creator_browse WHERE scope=? AND kind='works-pending' AND work='' AND page=''`, a.MID)
		return nil
	})
	return s, err
}
