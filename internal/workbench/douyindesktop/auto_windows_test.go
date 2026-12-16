package douyindesktop

import (
	"context"
	"testing"
	"time"

	sb "wechat-bot/internal/stationbrowser"
)

func TestDesktopAutoScope(t *testing.T) {
	l, q := relationLibrary(t)
	l.Filtered = func(string, string) (bool, error) { return false, nil }
	q.Action = "auto-status"
	result, _ := lockedAction(t.Context(), l, q)
	q.Version = result.(autoStatus).Version
	q.Action = "auto-start"
	for _, mode := range []string{"grant", "mark", "confirm", "version"} {
		bad := q
		bad.MarkRead, bad.Confirm = true, true
		switch mode {
		case "grant":
		case "mark":
			bad.MarkRead = false
		case "confirm":
			bad.Confirm = false
		case "version":
			bad.Version = ""
		}
		if _, err := lockedAction(t.Context(), l, bad); err == nil {
			t.Fatal("accepted", mode)
		}
		l.session.Likes = true
	}
	q.Confirm, q.MarkRead = true, true
	if _, e := lockedAction(t.Context(), l, q); e != nil {
		t.Fatal(e)
	}
	if _, e := lockedAction(t.Context(), l, q); e == nil {
		t.Fatal("replayed opt-in")
	}
}

func TestDesktopAutoNotices(t *testing.T) {
	for _, mode := range []string{"timer", "manual", "old", "missing", "future", "old-comment", "no-author", "self", "filter", "late-filter", "unlike", "uncertain", "liked", "receipt", "lost", "account", "revoke", "stop", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			l, q := relationLibrary(t)
			l.session.Likes = true
			owner := l.session.Account
			name, book, e := l.interactions(q.Work)
			if e != nil {
				t.Fatal(e)
			}
			var previous interactionRecord
			switch mode {
			case "unlike":
				previous.ManualUnlike = true
			case "uncertain":
				previous.Current.Like = "uncertain"
			case "receipt":
				previous.Current.Like = "liked"
			}
			book["600"] = previous
			if err := l.save(name, book); err != nil {
				t.Fatal(err)
			}
			ts := time.Now().Unix() - 2
			original := l.web.notices
			entered := make(chan struct{})
			done := make(chan struct{})
			reads, clicks, checks := 0, 0, 0
			l.web.notices = func(ctx context.Context, path string, in sb.DouyinNoticeRequest, g func() error) (sb.DouyinNoticePage, error) {
				reads++
				if mode == "stop" {
					close(entered)
					<-ctx.Done()
					close(done)
					return sb.DouyinNoticePage{}, ctx.Err()
				}
				pg, err := original(ctx, path, in, g)
				row := pg.Items[0]
				row.ID = "102"
				row.CreatedAt = ts
				switch mode {
				case "old":
					row.CreatedAt -= 60
				case "missing":
					row.CreatedAt = 0
				case "future":
					row.CreatedAt += 120
				case "timer":
					if reads == 1 {
						pg.Next = sb.DouyinNoticeCheckpoint{Pages: 1, Digest: [32]byte{27}}
						pg.HasMore = true
						pg.Items = nil
						return pg, nil
					}
					if in.After.Pages != 1 || in.After.Digest[0] != 27 {
						return sb.DouyinNoticePage{}, errTarget
					}
				}
				pg.Items = []sb.DouyinNotice{row}
				return pg, err
			}
			read := l.web.relation
			l.web.relation = func(ctx context.Context, path string, in sb.DouyinCommentRelationRequest, g func() error) (sb.DouyinCommentRelation, error) {
				if mode == "revoke" {
					close(entered)
					<-ctx.Done()
					close(done)
					return sb.DouyinCommentRelation{}, ctx.Err()
				}
				r, e := read(ctx, path, in, g)
				r.CreatedAt = ts
				if in.TargetID == "600" {
					switch mode {
					case "old-comment":
						r.CreatedAt -= 60
					case "liked":
						r.Liked = true
					case "no-author":
						r.SecUID = ""
					case "self":
						r.AuthorUID = "901"
					}
				}
				return r, e
			}
			if mode == "account" {
				l.web.identity = func(context.Context, string, func() error) (string, string, error) { return "notice", "other", nil }
			}
			l.Filtered = func(account, text string) (bool, error) {
				if account != owner {
					return true, errSession
				}
				if text != "" {
					checks++
				}
				return mode == "filter" && text != "" || mode == "late-filter" && checks > 1, nil
			}
			l.web.like = func(ctx context.Context, _ string, in sb.DouyinCommentLikeRequest, g func() error) (sb.DouyinCommentLikeResult, error) {
				var out sb.DouyinCommentLikeResult
				if in.CommentID != "600" || in.RootCommentID != "400" || in.ExpectedAuthorID != "author_1" || in.ExpectedText != "谢谢你的回复！" || in.CreatorAccount != owner {
					return out, errTarget
				}
				if mode == "disconnect" {
					close(entered)
					<-ctx.Done()
					close(done)
				}
				if err := in.BeforeSubmit(ctx); err != nil {
					return out, err
				}
				clicks++
				if mode == "lost" {
					return out, sb.ErrDouyinInteractionUnknown
				}
				out.State, out.Code = sb.DouyinInteractionApplied, "applied"
				return out, nil
			}
			q.Action = "auto-status"
			status, _ := lockedAction(t.Context(), l, q)
			q.Action, q.Version, q.Confirm, q.MarkRead = "auto-start", status.(autoStatus).Version, true, true
			started, e := lockedAction(t.Context(), l, q)
			if e != nil {
				t.Fatal(e)
			}
			l.mu.Lock()
			a := l.auto
			a.since = ts - 10
			a.likes.since = a.since
			if mode != "manual" {
				l.autoView.Next = 1
				a.wake <- struct{}{}
			}
			l.mu.Unlock()
			if mode == "manual" {
				q.Action = "notice-sync"
				for range 2 {
					if _, err := lockedAction(t.Context(), l, q); err != nil {
						t.Fatal(err)
					}
					waitForAuto(t, l, a, 1)
				}
			}
			switch mode {
			case "stop", "revoke", "disconnect":
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("no browser call")
				}
				q.Version = started.(autoStatus).Version
				q.Action = map[string]string{"stop": "auto-stop", "revoke": "notice-disable", "disconnect": "disconnect"}[mode]
				if _, e := lockedAction(t.Context(), l, q); e != nil {
					t.Fatal(e)
				}
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Fatal("not cancelled")
				}
				l.profileUse.Lock()
				l.profileUse.Unlock()
			default:
				waitForAuto(t, l, a, 0)
			}
			l.mu.Lock()
			defer l.mu.Unlock()
			expected := 0
			if mode == "manual" || mode == "timer" || mode == "lost" {
				expected = 1
			}
			if clicks != expected || mode == "timer" && reads != 2 || mode == "manual" && (a.liked != 1 || reads != 2) || mode == "late-filter" && checks != 2 {
				t.Fatal("clicks, reads, filters", clicks, reads, checks, l.autoView)
			}
			stopped := mode == "revoke" || mode == "disconnect" || mode == "stop" || mode == "lost" || mode == "account"
			if stopped == l.autoView.Likes {
				t.Fatal(l.autoView)
			}
			if expected > 0 {
				_, updated, e := l.interactions(q.Work)
				want := "liked"
				if mode == "lost" {
					want = "uncertain"
				}
				if e != nil || updated["600"].Current.Like != want {
					t.Fatal(updated, e)
				}
			}
		})
	}
}

func waitForAuto(t *testing.T, l *Library, a *autoRun, processed int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		idle := l.auto != a || l.autoView.Next > time.Now().Unix() && a.after.Pages == 0 && len(a.queue) == 0 && a.liked+a.skipped+a.replied >= processed && l.profileUse.TryLock()
		if idle && l.auto == a {
			l.profileUse.Unlock()
		}
		l.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("worker did not finish")
}
