package bilidesktop

import (
	"context"
	"database/sql"
	"errors"

	"wechat-bot/internal/workbench/bilibili"
)

func (l *Library) reviewCatalog(ctx context.Context, db *sql.DB, mid, id string) ([]work, int64, error) {
	if dynamic := bilibili.DynamicID(id); dynamic != "" {
		var catalog dynamicCatalog
		at, err := l.cache(ctx, db, mid, "dynamics", "", &catalog, false)
		if err != nil {
			return nil, 0, err
		}
		for _, item := range catalog.Items {
			if item.DynamicID == dynamic {
				item.ID = id
				return []work{{WorkItem: item}}, at, nil
			}
		}
		return nil, at, nil
	}
	var works []work
	at, err := l.cache(ctx, db, mid, "works", "", &works, false)
	return works, at, err
}

func (l *Library) CommentRoot(ctx context.Context, mid, login, workID, target string) (string, error) {
	if !l.CurrentLogin(mid, login) {
		return "", errChanged
	}
	db, err := l.open(ctx)
	if err != nil {
		return "", err
	}
	defer db.Close()
	catalog, _, err := l.reviewCatalog(ctx, db, mid, workID)
	if err != nil {
		return "", err
	}
	for _, w := range catalog {
		if w.ID != workID {
			continue
		}
		var snap bilibili.Snapshot
		if _, err = l.cache(ctx, db, mid, "comments", workID, &snap, false); err != nil {
			return "", err
		}
		if root := snap.CommentRoot(target); root != "" {
			return root, nil
		}
		break
	}
	return "", errors.New("本机未找到这条评论，请先刷新作品和评论，或到平台核对")
}

// Review is intentionally read-only and uses the same complete snapshot as
// the page. No platform traffic is triggered by generating or editing drafts.
func (l *Library) Review(ctx context.Context, mid, revision, id string) (bilibili.ReviewSet, error) {
	var empty bilibili.ReviewSet
	a, err := l.session()
	if err != nil || mid == "" || a.MID != mid || a.Revision != revision {
		return empty, errChanged
	}
	db, err := l.open(ctx)
	if err != nil {
		return empty, err
	}
	defer db.Close()
	works, catalogAt, err := l.reviewCatalog(ctx, db, mid, id)
	if err != nil {
		return empty, err
	}
	for _, w := range works {
		if w.ID != id {
			continue
		}
		var cache commentCache
		at, err := l.cache(ctx, db, mid, "comments", id, &cache, false)
		snap := cache.Snapshot
		if err != nil {
			return empty, err
		}
		snap.Checked = at
		if err := l.applyLikes(mid, id, &snap); err != nil {
			return empty, err
		}
		set, err := snap.Review(mid)
		if err != nil {
			return empty, err
		}
		set.CatalogAt = catalogAt
		set.AID, set.Title, set.Description = w.AID, w.Title, w.Text
		if w.DynamicID != "" {
			if !positive.MatchString(cache.AreaID) || !positive.MatchString(cache.AreaType) || !l.CurrentLogin(mid, revision) {
				return empty, errors.New("请重新同步本人动态评论")
			}
			var detail dynamicDetail
			set.DetailAt, err = l.cache(ctx, db, mid, "dynamic-detail", "post-"+w.DynamicID, &detail, false)
			if err != nil {
				return empty, err
			}
			if set.DetailAt != 0 {
				if detail.Item.DynamicID != w.DynamicID || !l.CurrentLogin(mid, revision) {
					return empty, errChanged
				}
				set.Description = detail.Item.Text
			}
			set.AID, set.AreaType = cache.AreaID, cache.AreaType
			return set, nil
		}
		var note ownerNote
		set.NoteAt, err = l.cache(ctx, db, mid, "note", id, &note, false)
		if err != nil {
			return empty, err
		}
		set.Note, set.NoteVersion = note.Text, note.Version
		if current, err := l.session(); err != nil || current.Revision != revision {
			return empty, errChanged
		}
		return set, nil
	}
	return empty, errors.New("作品已变化，请刷新作品")
}

// Compare snapshot timestamps without decrypting the whole comment thread
// on every cancellation check. Authorisation is tied to the same login.
func (l *Library) ReviewCurrent(ctx context.Context, mid, revision, id string, set bilibili.ReviewSet) bool {
	a, err := l.session()
	if err != nil || a.MID != mid || a.Revision != revision {
		return false
	}
	db, err := l.open(ctx)
	if err != nil {
		return false
	}
	defer db.Close()
	checked := func(kind, work string, want int64) bool {
		var got int64
		err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(checked),0) FROM creator_browse WHERE scope=? AND kind=? AND work=? AND page=''`, mid, kind, work).Scan(&got)
		return err == nil && got == want
	}
	if dynamic := bilibili.DynamicID(id); dynamic != "" {
		return checked("dynamics", "", set.CatalogAt) && checked("comments", id, set.Checked) && checked("dynamic-detail", "post-"+dynamic, set.DetailAt)
	}
	return checked("works", "", set.CatalogAt) && checked("comments", id, set.Checked) && checked("note", id, set.NoteAt)
}

// CachedCommentIDs recovers pre-index draft references without requesting a
// platform refresh or confusing a saved draft with a currently valid target.
func (l *Library) CachedCommentIDs(ctx context.Context, mid, login string, add func(string, string)) error {
	if mid == "" || !l.CurrentLogin(mid, login) {
		return errChanged
	}
	db, e := l.open(ctx)
	if e != nil {
		return e
	}
	defer db.Close()
	rows, e := db.QueryContext(ctx, "SELECT work FROM creator_browse WHERE scope=? AND kind='comments' AND page=''", mid)
	if e != nil {
		return errStorage
	}
	var works []string
	for rows.Next() {
		var work string
		if rows.Scan(&work) != nil {
			rows.Close()
			return errStorage
		}
		works = append(works, work)
	}
	rows.Close()
	if rows.Err() != nil {
		return errStorage
	}
	for _, work := range works {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var snap bilibili.Snapshot
		if _, e = l.cache(ctx, db, mid, "comments", work, &snap, false); e != nil {
			return e
		}
		snap.VisitCommentIDs(func(id string) { add(work, id) })
	}
	if !l.CurrentLogin(mid, login) {
		return errChanged
	}
	return nil
}
