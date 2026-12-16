package bilidesktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"wechat-bot/internal/workbench/biliplatform"
)

// Neither observations nor notes can settle a platform receipt or release a reservation.
func (r cleanupReceipt) pending(key string) bool {
	if r.State != "unknown" && r.State != "accepted" {
		return false
	}
	if !positive.MatchString(r.UID) || !positive.MatchString(r.Root) || !positive.MatchString(r.Target) || !cleanupWork.MatchString(r.Work) {
		return false
	}
	return key == r.Work+"/"+r.Target || key == "block/"+r.UID
}

func (l *Library) cleanupReviewRow(a account, key string, r cleanupReceipt) map[string]any {
	raw, _ := json.Marshal(r)
	return map[string]any{
		"id": key, "proof": l.ticket(a, "cleanup-review/"+key+"/"+string(raw)),
		"bvid": r.Work, "root": r.Root, "target": r.Target, "uid": r.UID, "name": r.Name, "at": r.At,
		"state": r.State, "block": strings.HasPrefix(key, "block/"), "observed": r.Observation, "checked": r.Checked, "note": r.Note,
	}
}

func (l *Library) reviewCleanup(ctx context.Context, a account, q cleanupInput) (any, error) {
	if !l.CurrentLogin(a.MID, a.Revision) {
		return nil, errChanged
	}
	d, err := l.cleanupState(ctx, a.MID, nil)
	if err != nil {
		return nil, err
	}
	if q.Action == "pending" {
		keys := []string{}
		for k, r := range d.Receipts {
			if r.pending(k) {
				keys = append(keys, k)
			}
		}
		slices.SortFunc(keys, func(x, y string) int {
			a, b := d.Receipts[x].At, d.Receipts[y].At
			if a > b {
				return -1
			}
			if a < b {
				return 1
			}
			return strings.Compare(x, y)
		})
		if q.Offset < 0 || q.Offset > len(keys) {
			return nil, errCleanup
		}
		size := q.Size
		if size == 0 {
			size = 10
		}
		if size < 1 {
			return nil, errCleanup
		}
		end := q.Offset + min(size, len(keys)-q.Offset)
		rows := make([]map[string]any, 0, end-q.Offset)
		for _, key := range keys[q.Offset:end] {
			rows = append(rows, l.cleanupReviewRow(a, key, d.Receipts[key]))
		}
		return map[string]any{"account_mid": a.MID, "items": rows, "total": len(keys), "next": end, "has_more": end < len(keys)}, nil
	}
	r := d.Receipts[q.ID]
	if !r.pending(q.ID) || q.Proof != l.cleanupReviewRow(a, q.ID, r)["proof"] {
		return nil, errCleanup
	}
	original := r
	switch q.Action {
	case "inspect":
		unlock, e := l.cleanupLock(a)
		if e != nil {
			return nil, e
		}
		defer unlock()
		r.Observation, e = l.observeCleanup(ctx, a, r, strings.HasPrefix(q.ID, "block/"))
		if e != nil {
			return nil, e
		}
		r.Checked = time.Now().UnixMilli()
	case "note":
		r.Note = strings.TrimSpace(q.Note)
	default:
		return nil, errCleanup
	}
	_, err = l.cleanupState(ctx, a.MID, func(current *cleanupData) error {
		if ctx.Err() != nil || !l.CurrentLogin(a.MID, a.Revision) {
			return errChanged
		}
		if current.Receipts[q.ID] != original {
			return errCleanup
		}
		current.Receipts[q.ID] = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"account_mid": a.MID, "item": l.cleanupReviewRow(a, q.ID, r)}, nil
}

func (l *Library) observeCleanup(ctx context.Context, a account, r cleanupReceipt, block bool) (string, error) {
	nav, err := l.cleanupLogin(ctx, a)
	if err != nil {
		return "", err
	}
	if block {
		relation, outgoing, e := l.cleanupRelation(ctx, a, r.UID, nav)
		if e != nil {
			return "", e
		}
		if outgoing {
			return "当前账号已拉黑该用户", nil
		}
		if relation == "unknown" {
			return "当前拉黑关系无法核实", nil
		}
		return "本次未查到当前账号主动拉黑该用户", nil
	}
	aid, err := l.cleanupOwner(ctx, a, r.Work)
	if err != nil {
		return "", err
	}
	read := l.reader(a.Cookie)
	get := func(ctx context.Context, path string, params url.Values) (map[string]any, error) {
		if !l.CurrentLogin(a.MID, a.Revision) {
			return nil, errChanged
		}
		return read(ctx, path, params)
	}
	parent, children, err := biliplatform.VerifiedThread(ctx, get, aid, r.Root)
	if errors.Is(err, errClosed) {
		return "评论区已关闭，无法核实", nil
	}
	if errors.Is(err, biliplatform.ErrMissing) {
		return "本次未查到原评论楼层", nil
	}
	if err != nil {
		return "", err
	}
	for _, row := range append(children, parent) {
		if id(row, "rpid") == r.Target {
			if id(row, "mid") != r.UID {
				return "", errCleanup
			}
			return "原评论仍可见", nil
		}
	}
	return "本次未在原楼层查到这条回复", nil
}
