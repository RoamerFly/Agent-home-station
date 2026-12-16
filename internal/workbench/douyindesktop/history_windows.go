package douyindesktop

import (
	"context"
	"encoding/hex"
	"errors"

	"wechat-bot/internal/workbench/douyincoord"
	"wechat-bot/internal/workbench/reviewdata"
)

var errNotCached = errors.New("本机未找到这条评论，请先刷新作品、评论和对应楼层，或到平台核对")

// The creator identity and reachable works come only from the active profile.
// Never enumerate other accounts' hashed cache filenames.
func (l *Library) pendingReceipts(ctx context.Context, q request) (any, error) {
	owner, err := l.active()
	if err != nil {
		return nil, err
	}
	var c catalog
	if err := l.read(cacheName(owner), &c); err != nil {
		return nil, err
	}
	if len(c.Keys) == 0 {
		return nil, errors.New("请先同步本人作品，再查看待核对记录")
	}
	var details []pendingDetail
	unreadable := 0
	for _, w := range c.Works {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !numeric.MatchString(w.ID) || q.Action != "pending" && w.ID != q.Work {
			continue
		}
		// Historical rounds can outlive receipt status changes. Resolve only
		// through this login's currently accessible work and local pages.
		if q.Action == "locate-comment" {
			if w.Kind == "unknown" || !numeric.MatchString(q.Comment) {
				return nil, errTarget
			}
			root, err := l.locateComment(ctx, w.ID, q.Comment)
			if err != nil {
				return nil, err
			}
			return map[string]string{"root": root}, nil
		}
		_, book, e := l.interactions(w.ID)
		if e != nil {
			if q.Action != "pending" {
				return nil, e
			}
			unreadable++
			continue
		}
		reviews := receiptReviews{}
		if q.Action != "locate" {
			if e := l.read(reviewFile(owner, w.ID), &reviews); e != nil {
				if q.Action != "pending" {
					return nil, e
				}
				unreadable++
				continue
			}
		}
		for id, r := range book {
			p := reviewdata.PendingReceipt{Work: w.ID, ID: id, Like: r.Current.Like == "uncertain", Reply: r.Current.Reply == "uncertain"}
			if !p.Unresolved() || !numeric.MatchString(id) {
				continue
			}
			if q.Action == "pending" {
				details = append(details, detailFor(q.Revision, p, r.Current, reviews[id]))
				continue
			}
			if id != q.Comment {
				continue
			}
			if q.Action != "locate" {
				return l.reviewReceipt(ctx, q, c, w, p, r.Current, reviews)
			}
			if w.Kind == "unknown" {
				return nil, errTarget
			}
			root, e := l.locateComment(ctx, w.ID, id)
			if e != nil {
				return nil, e
			}
			return map[string]string{"root": root}, nil
		}
	}
	if q.Action != "pending" {
		return nil, errTarget
	}
	return map[string]any{"details": details, "pending": len(details), "partial_catalog": !c.Complete, "unreadable": unreadable}, nil
}

func (l *Library) locateComment(ctx context.Context, workID, target string) (string, error) {
	var main thread
	if err := l.read(l.threadName(workID, ""), &main); err != nil {
		return "", err
	}
	var roots []string
	for key, n := "", 0; n < len(main.Pages); n++ {
		page, ok := main.Pages[key]
		if !ok {
			break
		}
		for _, row := range page.Items {
			if row.ID == target {
				return target, nil
			}
			if row.HasReplies && numeric.MatchString(row.ID) {
				roots = append(roots, row.ID)
			}
		}
		if page.Complete || page.Next == "" {
			break
		}
		key = page.Next
	}
	for _, root := range roots {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if _, err := l.cachedComment(workID, root, target); err == nil {
			return root, nil
		} else if !errors.Is(err, errPage) {
			return "", err
		}
	}
	return "", errNotCached
}

// Older books were named by a one-way digest of account/work. Only
// discover them via this account's catalog, never by opening other profiles.
func (l *Library) importHistory(ctx context.Context, q request) (douyincoord.Report, error) {
	var empty douyincoord.Report
	owner, e := l.active()
	if e != nil {
		return empty, e
	}
	if !l.profileUse.TryLock() {
		return empty, errPreviewBusy
	}
	defer l.profileUse.Unlock()
	var c catalog
	if e := l.read(cacheName(owner), &c); e != nil {
		return empty, e
	}
	if len(c.Keys) == 0 {
		return empty, errors.New("请先同步本人公开作品，再核对互动记录")
	}
	a := douyincoord.Archive{PartialCatalog: !c.Complete}
	for _, w := range c.Works {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		if !numeric.MatchString(w.ID) {
			a.Unverified++
			continue
		}
		var book interactionBook
		// Do not read through interactions(): it overlays the new shared state.
		if err := l.read("interactions-"+cacheName(owner+"/"+w.ID), &book); err != nil {
			a.Unreadable++
			continue
		}
		var shared douyincoord.History
		for id, r := range book {
			v := r.Current
			if v.Version == "" {
				a.Unverified++
				continue
			}
			old := douyincoord.State{Like: v.Like, ManualUnlike: r.ManualUnlike, Reply: v.Reply, ReplyID: v.ReplyID}
			if v.Like == "unliked" && r.CheckedOnly && !r.ManualUnlike {
				// A read-only observation of an unliked comment is not a manual veto.
				old.Like = ""
			}
			if v.Reply == "accepted" {
				verified := false
				for digest, remote := range r.Sent {
					buf, e := hex.DecodeString(digest)
					if e == nil && len(buf) == 32 && remote == v.ReplyID {
						verified = true
						break
					}
				}
				if !verified {
					// A newer book may contain an overlay from the station, without its
					// private digest. Such a receipt is already covered by the shared file.
					if shared == nil {
						shared, e = l.coord.Read(owner, w.ID)
						if e != nil {
							return empty, e
						}
					}
					if shared[id].ReplyID != v.ReplyID || shared[id].Reply != "accepted" {
						a.Unverified++
					}
					old.Reply, old.ReplyID = "", ""
				}
			}
			a.Add(w.ID, id, old)
		}
	}
	return l.coord.MergeArchive(ctx, owner, "desktop/"+q.Revision, a, q.Confirm, q.Version, func() error {
		if l.life.Err() != nil || l.session.Revision != q.Revision {
			return errSession
		}
		return ctx.Err()
	})
}
