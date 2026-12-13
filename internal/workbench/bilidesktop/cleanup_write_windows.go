package bilidesktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/bilicoord"
	"wechat-bot/internal/workbench/biliplatform"
)

func (l *Library) removeSelected(ctx context.Context, a account, q cleanupInput) (any, error) {
	if !cleanupID.MatchString(q.Request) || !cleanupWork.MatchString(q.Work) || !positive.MatchString(q.Root) || !positive.MatchString(q.Target) || !positive.MatchString(q.Author) || q.Author == a.MID {
		return nil, errCleanup
	}
	unlock, e := l.cleanupLock(a)
	if e != nil {
		return nil, e
	}
	defer unlock()
	s, at, e := l.cleanupSource(ctx, a, q.Work, false)
	if e != nil {
		return nil, e
	}
	for _, r := range s.rows(q.Work) {
		if r.Root != q.Root || r.ID != q.Target || r.UID != q.Author {
			continue
		}
		if q.Thread != (len(r.Children) > 0) || q.Proof != l.rowProof(a, r, at) {
			return nil, errCleanup
		}
		state, e := l.cleanupWrite(ctx, a, r, "", q.ByUID, false)
		if e != nil {
			return nil, e
		}
		if state == "missing" {
			return map[string]any{"state": "not_submitted", "target_unavailable": true}, nil
		}
		if state != "accepted" {
			return nil, errCleanup
		}
		fresh, e := l.scanCleanup(ctx, a, r.Work)
		if e == nil && !fresh.Snap.Closed {
			e = l.verifyRemoved(ctx, a, fresh, r.Work, []string{r.key()})
		}
		if e != nil || fresh.Snap.Closed {
			return map[string]any{"state": "unknown", "round_warning": "平台已受理，尚未确认移除。请刷新评论核对。"}, nil
		}
		return map[string]any{"state": "accepted", "round_warning": "已复核移除"}, nil
	}
	return nil, errCleanup
}

func (l *Library) verifyRemoved(ctx context.Context, a account, fresh cleanupSnapshot, work string, keys []string) error {
	if fresh.Snap.Closed || fresh.Login != a.Revision {
		return errCleanup
	}
	present := map[string]bool{}
	for _, r := range fresh.rows(work) {
		present[r.key()] = true
	}
	unlock, e := hostfile.TryLock(filepath.Join(l.dir, "sync.lock"))
	if e != nil {
		return errCleanupBusy
	}
	defer unlock()
	if !l.CurrentLogin(a.MID, a.Revision) {
		return errChanged
	}
	var removed []cleanupReceipt
	pending := false
	_, e = l.cleanupState(ctx, a.MID, func(d *cleanupData) error {
		for _, k := range keys {
			r, ok := d.Receipts[k]
			if !ok || r.Work != work || r.State != "accepted" && r.State != "verified" {
				return errCleanup
			}
			if present[k] {
				pending = true
				continue
			}
			r.State = "verified"
			d.Receipts[k] = r
			removed = append(removed, r)
		}
		return nil
	})
	if e != nil {
		return e
	}
	if len(removed) > 0 {
		db, e := l.open(ctx)
		if e != nil {
			return e
		}
		defer db.Close()
		var snap bilibili.Snapshot
		at, e := l.cache(ctx, db, a.MID, "comments", work, &snap, false)
		if e != nil {
			return e
		}
		if at > 0 {
			if snap.Deleted == nil {
				snap.Deleted = map[string]bool{}
			}
			changed := false
			for _, r := range removed {
				if snap.Deleted[r.Target] {
					continue
				}
				snap.Deleted[r.Target] = true
				changed = true
				if r.Root == r.Target {
					for _, child := range snap.Threads[r.Root] {
						snap.Deleted[id(child, "rpid")] = true
					}
				} else {
					for _, root := range snap.Roots {
						if id(root, "rpid") == r.Root {
							count := 0
							for _, child := range snap.Threads[r.Root] {
								if !snap.Deleted[id(child, "rpid")] {
									count++
								}
							}
							root["rcount"] = strconv.Itoa(count)
						}
					}
				}
			}
			if changed {
				if _, e = l.cache(ctx, db, a.MID, "comments", work, snap, true); e != nil {
					return e
				}
			}
		}
	}
	if pending {
		return errors.New("平台已受理，但列表仍有原评论，请稍后复核")
	}
	return nil
}

// Re-read the complete thread. A root confirmation cannot cover replies that
// arrived after the user reviewed the original selection.
func (l *Library) checkDelete(ctx context.Context, a account, r cleanupRow) error {
	aid, e := l.cleanupOwner(ctx, a, r.Work)
	if e != nil {
		return e
	}
	if aid != r.AID {
		return errCleanup
	}
	root, children, e := biliplatform.VerifiedThread(ctx, l.reader(a.Cookie), aid, r.Root)
	if e != nil {
		return e
	}
	if r.ID == r.Root {
		if cleanupIdentity(comment(root)) != r.Identity {
			return errCleanup
		}
		for _, raw := range children {
			c := comment(raw)
			if r.Children[id(c, "rpid")] != cleanupIdentity(c) {
				return errCleanup
			}
		}
		return nil
	}
	for _, raw := range children {
		if id(raw, "rpid") == r.ID {
			if cleanupIdentity(comment(raw)) != r.Identity {
				return errCleanup
			}
			return nil
		}
	}
	return biliplatform.ErrMissing
}

func (l *Library) cleanupWrite(ctx context.Context, a account, r cleanupRow, job string, byUID, block bool) (string, error) {
	if !positive.MatchString(r.UID) || r.UID == a.MID || byUID && block {
		return "", errCleanup
	}
	d, e := l.cleanupState(ctx, a.MID, nil)
	if e != nil {
		return "", e
	}
	if e = cleanupWait(ctx, time.Until(d.Next)); e != nil {
		return "", e
	}
	release, e := hostfile.TryLock(filepath.Join(l.dir, "sync.lock"))
	if e != nil {
		return "", errCleanupBusy
	}
	defer release()
	lease, e := bilicoord.Acquire(l.base, a.MID)
	if e != nil {
		return "", e
	}
	defer lease.Close()
	nav, e := l.cleanupLogin(ctx, a)
	if e != nil {
		return "", e
	}
	auth := http.Request{Header: http.Header{"Cookie": []string{a.Cookie}}}
	csrf, e := auth.Cookie("bili_jct")
	if e != nil || csrf.Value == "" {
		return "", errChanged
	}
	key := r.key()
	path := "/x/v2/reply/del"
	values := url.Values{"oid": {r.AID}, "rpid": {r.ID}, "type": {"1"}, "csrf": {csrf.Value}, "csrf_token": {csrf.Value}}
	if block {
		receipt := d.Receipts[key]
		if job == "" || receipt.Job != job || receipt.State != "verified" || receipt.UID != r.UID {
			return "", errCleanup
		}
		key = "block/" + r.UID
		path = biliplatform.CleanupBlockPath
		values = url.Values{"fid": {r.UID}, "act": {"5"}, "re_src": {"11"}, "csrf": {csrf.Value}}
	} else {
		if e = l.checkDelete(ctx, a, r); e != nil {
			if errors.Is(e, biliplatform.ErrMissing) {
				return "missing", nil
			}
			return "", e
		}
	}
	if !byUID {
		relation, already, e := l.cleanupRelation(ctx, a, r.UID, nav)
		if e != nil {
			return "", e
		}
		if block && already {
			return "already_blocked", nil
		}
		if relation != "blocked" {
			if block && relation == "unmarked" {
				return "skipped", nil
			}
			return "", errCleanup
		}
	}
	if prior := d.Receipts[key]; prior.State == "unknown" {
		return "", errCleanupUnknown
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://api.bilibili.com"+path, strings.NewReader(values.Encode()))
	if e != nil {
		return "", errCleanup
	}
	req.GetBody = nil
	req.Header.Set("Cookie", a.Cookie)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Origin", "https://www.bilibili.com")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	var reservation *bilicoord.Reservation
	if !block {
		reservation, e = lease.Reserve(r.Work, r.ID, "delete", false, 0)
		if e != nil {
			return "", e
		}
	}
	_, e = l.cleanupState(ctx, a.MID, func(state *cleanupData) error {
		if ctx.Err() != nil || job != "" && !state.Job.allows(a, job) {
			return errCleanup
		}
		if block && (!state.Job.Block || state.Job.Phase != "block") {
			return errCleanup
		}
		if prev := state.Receipts[key]; prev.State == "unknown" || !block && prev.State != "" {
			return errCleanupUnknown
		}
		state.Next = time.Now().Add(6 * time.Second)
		state.Receipts[key] = cleanupReceipt{Job: job, Work: r.Work, Root: r.Root, Target: r.ID, UID: r.UID, Name: r.Name, At: time.Now().UnixMilli(), State: "unknown"}
		return nil
	})
	if e != nil {
		if reservation != nil {
			_ = reservation.Finish("not_submitted")
		}
		return "", e
	}
	outcome, e := l.sendCleanup(req, values, block)
	if reservation != nil {
		shared := outcome
		if shared == "missing" {
			shared = "not_submitted"
		}
		if reservation.Finish(shared) != nil {
			return "", errCleanupUnknown
		}
	}
	save, stop := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer stop()
	_, saveErr := l.cleanupState(save, a.MID, func(d *cleanupData) error {
		receipt := d.Receipts[key]
		if receipt.Job != job || receipt.State != "unknown" {
			return errCleanupUnknown
		}
		switch outcome {
		case "accepted":
			receipt.State = "accepted"
			if block {
				receipt.State = "blocked"
			}
			d.Receipts[key] = receipt
		case "missing", "not_submitted":
			delete(d.Receipts, key)
		}
		return nil
	})
	if saveErr != nil {
		return "", errCleanupUnknown
	}
	return outcome, e
}
func (l *Library) sendCleanup(req *http.Request, values url.Values, block bool) (string, error) {
	resp, e := l.client.Do(req)
	if e != nil {
		return "unknown", errCleanupUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 || resp.StatusCode == 412 {
		return "not_submitted", l.throttle(resp)
	}
	if resp.StatusCode != 200 {
		return "unknown", errCleanupUnknown
	}
	var env struct {
		Code *int
		Data map[string]any
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	dec.UseNumber()
	if dec.Decode(&env) != nil || env.Code == nil || dec.Decode(new(any)) != io.EOF {
		return "unknown", errCleanupUnknown
	}
	if !block && (*env.Code == 12006 || *env.Code == 12022) {
		return "missing", nil
	}
	if *env.Code != 0 {
		return "unknown", errCleanupUnknown
	}
	for _, k := range []string{"oid", "rpid", "fid"} {
		if val := id(env.Data, k); val != "" && val != values.Get(k) {
			return "unknown", errCleanupUnknown
		}
	}
	return "accepted", nil
}
