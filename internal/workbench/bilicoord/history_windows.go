package bilicoord

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/creatorledger"
	"wechat-bot/internal/workspacefs"
)

// Read a consistent snapshot without invoking openCreatorLedger, which
// performs schema upgrades and retires old jobs. Do not fetch text or drafts.
func readLegacyInteractions(ctx context.Context, ledger, scope string, history *History) error {
	return creatorledger.Snapshot(ctx, filepath.Join(ledger, "rounds.sqlite"), func(tx *sql.Tx) error {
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
				var v State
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
		return nil
	})
}

var errHistory = errors.New("无法完整核对工作站的互动记录，未同步。请检查本机账本和操作回执")

func readOperationHistory(ctx context.Context, ops, mid string, history *History) error {
	root, err := workspacefs.OpenPath(ops)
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
			DynamicID                               string `json:"dynamic_id"`
			Kind, Action, State, Root, Target, BVID string
			Liked                                   *bool
		}
		if json.Unmarshal(raw, &r) != nil {
			return errHistory
		}
		if r.MID != mid || r.State != "accepted" && r.State != "unknown" && r.State != "uncertain" {
			continue
		}
		if r.Target == "" {
			r.Target = r.Root
		}
		work := r.BVID
		switch r.Kind {
		case "video":
			if !video.MatchString(work) {
				continue
			}
		case "dynamic":
			work = bilibili.DynamicWork(r.DynamicID)
			if work == "" {
				continue
			}
		default:
			continue
		}
		if !number.MatchString(r.Target) {
			continue
		}
		existing := history.Get(work, r.Target)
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
			if r.Kind == "video" && existing.Like == "manual_unliked" || existing.LikeAt >= at {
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
		history.put(work, r.Target, existing)
	}
	return nil
}

// Archive contains owner-resolved locations, never paths from the client.
type Archive struct {
	Ledger, Operations, Scope, MID string
}

type Report struct {
	MID     string `json:"account_mid"`
	Version string `json:"version,omitempty"`
	Changes int    `json:"changes"`
	Pending int    `json:"pending"`
	Added   int    `json:"added"`
}

// Merge reads an account snapshot under the same lock as comment submission.
// Without a version it only previews. A confirmation binds the exact delta
// and destination revision, without holding the lock across a user prompt.
func (a Archive) Merge(ctx context.Context, base, version string, live func() bool) (Report, error) {
	if a.Scope == "" || !number.MatchString(a.MID) || !filepath.IsAbs(a.Ledger) || !filepath.IsAbs(a.Operations) {
		return Report{}, errHistory
	}
	lease, err := Acquire(base, a.MID)
	if err != nil {
		return Report{}, err
	}
	defer lease.Close()
	var imported History
	if readLegacyInteractions(ctx, a.Ledger, a.Scope, &imported) != nil || readOperationHistory(ctx, a.Operations, a.MID, &imported) != nil {
		return Report{}, errHistory
	}
	report := Report{MID: a.MID}
	delta := History{Revision: lease.Revision}
	for work, items := range imported.Works {
		for id, state := range items {
			old := lease.Get(work, id)
			if !lease.Import(work, id, state) {
				continue
			}
			next := lease.Get(work, id)
			if next.Reply == old.Reply {
				next.Reply = ""
			}
			if next.Like == old.Like {
				next.Like = ""
			}
			// An undated legacy uncertain like receives the current time on
			// import. Bind the decision, not the time of the preview request.
			next.LikeAt = 0
			delta.put(work, id, next)
			report.Changes++
			if next.Reply == "uncertain" || next.Like == "uncertain" {
				report.Pending++
			}
		}
	}
	raw, err := json.Marshal([]any{a.MID, a.Scope, delta})
	if err != nil {
		return Report{}, errHistory
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(raw))
	if ctx.Err() != nil || live == nil || !live() {
		return Report{}, errHistory
	}
	if version == "" {
		report.Version = fingerprint
		return report, nil
	}
	if version != fingerprint {
		return Report{}, errors.New("本机互动记录已变化，请重新核对后同步")
	}
	if report.Changes > 0 {
		if err := lease.Save(); err != nil {
			return Report{}, err
		}
		report.Added = report.Changes
	}
	return report, nil
}
