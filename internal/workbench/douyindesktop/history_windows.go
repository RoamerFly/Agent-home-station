package douyindesktop

import (
	"context"
	"encoding/hex"
	"errors"

	"wechat-bot/internal/workbench/douyincoord"
)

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
