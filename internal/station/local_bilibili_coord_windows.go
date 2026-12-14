package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/bilicoord"
	"wechat-bot/internal/workbench/publicationmedia"
	"wechat-bot/internal/workspacefs"
)

func coordinatePublication(p *apphost.Publisher) *apphost.Publisher {
	base, _ := os.UserCacheDir()
	return p.WithPublicationHistory("bilibili", bilicoord.PublicationLocker(base)).
		WithPublicationHistory("douyin", publicationmedia.PublicationLocker(base, "douyin"))
}

type stationVideoPermit struct {
	*bilicoord.Lease
	work, id, kind string
	batch          bool
	claim          *bilicoord.Reservation
}

func (p *stationVideoPermit) Prior() string {
	v := p.Get(p.work, p.id)
	if p.kind == "reply" {
		return v.Reply
	}
	if p.kind == "like" {
		return v.Like
	}
	return ""
}

func (p *stationVideoPermit) Reserve() error {
	claim, err := p.Lease.Reserve(p.work, p.id, p.kind, p.batch, 0)
	p.claim = claim
	return err
}
func (p *stationVideoPermit) Finish(state string) error {
	if p.claim == nil {
		return nil
	}
	return p.claim.Finish(state)
}

func videoCoordinator(base string) func(string, string, biliWorkbenchInput) (videoPermit, error) {
	return func(mid, work string, in biliWorkbenchInput) (videoPermit, error) {
		account, err := bilicoord.Acquire(base, mid)
		if err != nil {
			return nil, err
		}
		id, kind := in.Target, in.Action
		if id == "" {
			id = in.Root
		}
		if kind == "like" && !in.Liked {
			kind = "unlike"
		}
		return &stationVideoPermit{Lease: account, work: work, id: id, kind: kind, batch: in.expectedMID != ""}, nil
	}
}

func (b *biliWorkbench) interactionRoutes(auth *websession.Store, mux *http.ServeMux, h *localHomeService) {
	base, _ := os.UserCacheDir()
	b.coordinate = videoCoordinator(base)
	mux.HandleFunc("POST /api/local/apps/bilibili/workbench/share-receipts", auth.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in struct {
			MID string `json:"account_mid"`
		}
		if !websession.Decode(w, r, &in) {
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		owner, err := h.applicationOwner()
		a := b.savedSession()
		mid := a.MID
		if mid == "" {
			mid = biliCookieValue(a.Cookie, "DedeUserID")
		}
		if err != nil || a.Cookie == "" || mid != in.MID || !biliInteger.MatchString(mid) || b.powerCheck() != nil {
			websession.Fail(w, 409, "请核对当前主人身份和 B 站账号")
			return
		}
		scope := localCheckpointKey("creator-automation-v1", owner.FishID, owner.ID, "bilibili", mid)
		n, err := b.shareReceipts(r.Context(), base, h.dataDir, scope, mid)
		if err != nil {
			websession.Fail(w, 400, err.Error())
			return
		}
		websession.Respond(w, 200, map[string]any{"added": n, "account_mid": mid})
	}))
}

// Read a consistent snapshot without invoking openCreatorLedger, which
// performs schema upgrades and retires old jobs. Do not fetch text or drafts.
func readLegacyInteractions(ctx context.Context, data, scope string, history *bilicoord.History) error {
	root, err := workspacefs.OpenPath(filepath.Join(stationApplicationsDir(data), "creator-workbench"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	const name = "rounds.sqlite"
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		st, err := root.Lstat(name + suffix)
		if errors.Is(err, os.ErrNotExist) {
			if suffix == "" {
				return nil
			}
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return errHistory
		}
	}
	path, err := filepath.Abs(filepath.Join(root.Name(), name))
	if err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path)}
	db, err := sql.Open("sqlite", u.String()+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Explicit actions take priority over the automation view of the same target.
	for _, src := range []struct{ table, query string }{
		{"bili_human_action", `SELECT work,id,CASE WHEN kind='reply' THEN state ELSE '' END, CASE WHEN kind='like' THEN state ELSE '' END FROM bili_human_action WHERE scope=? AND kind IN ('reply','like')`},
		{"event", `SELECT work,id,reply_state,like_state FROM event WHERE scope=?`},
	} {
		var present int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", src.table).Scan(&present); err != nil {
			return err
		}
		if present == 0 {
			continue
		}
		rows, err := tx.QueryContext(ctx, src.query, scope)
		if err != nil {
			return err
		}
		for rows.Next() {
			var work, id string
			var v bilicoord.State
			if err := rows.Scan(&work, &id, &v.Reply, &v.Like); err != nil {
				rows.Close()
				return err
			}
			if v.Like == "uncertain" {
				v.LikeAt = time.Now().UnixMilli()
			}
			history.Import(work, id, v)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var errHistory = errors.New("无法完整核对工作站的互动记录，未同步。请检查本机账本和操作回执")

func (b *biliWorkbench) readOperationHistory(ctx context.Context, mid string, history *bilicoord.History) error {
	root, err := workspacefs.OpenPath(filepath.Join(b.dir, "operations"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		st, err := root.Lstat(e.Name())
		if err != nil || !st.Mode().IsRegular() {
			return errHistory
		}
		raw, err := root.ReadFile(e.Name())
		if err != nil {
			return err
		}
		var r struct {
			MID                                     string `json:"account_mid"`
			Kind, Action, State, Root, Target, BVID string
			Liked                                   *bool
		}
		if json.Unmarshal(raw, &r) != nil {
			return errHistory
		}
		if r.MID != mid || r.Kind != "video" || r.State != "accepted" && r.State != "unknown" && r.State != "uncertain" {
			continue
		}
		if r.Target == "" {
			r.Target = r.Root
		}
		existing := history.Get(r.BVID, r.Target)
		switch r.Action {
		case "reply":
			if r.State == "accepted" || existing.Reply == "" {
				if r.State == "accepted" {
					existing.Reply = "accepted"
				} else {
					existing.Reply = "uncertain"
				}
			}
		case "like":
			// Older files omitted the direction. A human-action row knows it.
			// Never guess that a manually removed like was a positive one.
			at := st.ModTime().UnixMilli()
			if existing.Like == "manual_unliked" || existing.LikeAt >= at {
				continue
			}
			if r.State != "accepted" {
				existing.Like = "uncertain"
			} else if r.Liked == nil {
				if existing.Like != "" {
					continue
				}
				existing.Like = "uncertain"
			} else if *r.Liked {
				existing.Like = "accepted"
			} else {
				existing.Like = "manual_unliked"
			}
			existing.LikeAt = at
		default:
			continue
		}
		if validCreatorWorkID("bilibili", r.BVID) && biliInteger.MatchString(r.Target) {
			if history.Works == nil {
				history.Works = map[string]map[string]bilicoord.State{}
			}
			if history.Works[r.BVID] == nil {
				history.Works[r.BVID] = map[string]bilicoord.State{}
			}
			history.Works[r.BVID][r.Target] = existing
		}
	}
	return nil
}

func (b *biliWorkbench) shareReceipts(ctx context.Context, base, data, scope, mid string) (int, error) {
	lease, err := bilicoord.Acquire(base, mid)
	if err != nil {
		return 0, err
	}
	defer lease.Close()
	var imported bilicoord.History
	if readLegacyInteractions(ctx, data, scope, &imported) != nil || b.readOperationHistory(ctx, mid, &imported) != nil {
		return 0, errHistory
	}
	n := 0
	for work, items := range imported.Works {
		for id, state := range items {
			if lease.Import(work, id, state) {
				n++
			}
		}
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if n > 0 {
		if err := lease.Save(); err != nil {
			return 0, err
		}
	}
	return n, nil
}
