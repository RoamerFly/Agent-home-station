package douyindesktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	sb "wechat-bot/internal/stationbrowser"
)

func relationLibrary(t *testing.T) (*Library, request) {
	t.Helper()
	l, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	l.web = fixtureBrowser()
	creator := fmt.Sprintf("%x", sha256.Sum256([]byte("901")))
	const work = "7181234567890123456"
	if err = l.setSession(session{Account: creator, NoticeAccount: "notice", NoticeEpoch: "one", Profile: "syntheticProfile12345", Comments: true}); err != nil {
		t.Fatal(err)
	}
	var c catalog
	if c.add(fixturePage(creator, 0), true) != nil || l.save(cacheName(creator), c) != nil {
		t.Fatal("catalog")
	}
	l.web.works = func(context.Context, string, sb.DouyinCreatorWorksRequest, func() error) (sb.DouyinCreatorWorksPage, error) {
		return fixturePage(creator, 0), nil
	}
	l.web.identity = func(context.Context, string, func() error) (string, string, error) { return "notice", creator, nil }
	l.web.notices = func(context.Context, string, sb.DouyinNoticeRequest, func() error) (sb.DouyinNoticePage, error) {
		return sb.DouyinNoticePage{Account: "notice", CreatorAccount: creator, PagesRead: 1, Items: []sb.DouyinNotice{{ID: "100", WorkID: work, Type: 31, Candidates: []sb.DouyinNoticeCandidate{{Path: "comment.comment.cid", ID: "600"}, {Path: "comment.parent_id", ID: "400"}}}}}, nil
	}
	out, e := lockedAction(t.Context(), l, request{Action: "notice-sync", Revision: l.session.Revision, MarkRead: true})
	if e != nil {
		t.Fatal(e)
	}
	row := out.(noticeList).Items[0]
	if !row.Observed || row.Version == "" {
		t.Fatal(row)
	}
	return l, request{Action: "notice-check", Notice: "100", Work: work, Version: row.Version, Revision: l.session.Revision}
}

func TestDesktopNoticeRelations(t *testing.T) {
	for _, mode := range []string{"normal", "other", "self", "pending", "wrong-root", "account", "rebind", "conflict", "stale", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			l, q := relationLibrary(t)
			original := l.web.relation
			calls := 0
			started := make(chan struct{})
			l.web.relation = func(ctx context.Context, path string, in sb.DouyinCommentRelationRequest, guard func() error) (sb.DouyinCommentRelation, error) {
				calls++
				if mode == "revoke" {
					close(started)
					<-ctx.Done()
					return sb.DouyinCommentRelation{}, ctx.Err()
				}
				if in.TargetID == "600" && in.RootID == "" {
					return sb.DouyinCommentRelation{}, sb.ErrDouyinCommentTargetPending
				}
				row, e := original(ctx, path, in, guard)
				switch mode {
				case "other":
					if row.CID == "500" {
						row.AuthorUID = "903"
					}
				case "self":
					if row.CID == "600" {
						row.AuthorUID = "901"
					}
				case "pending":
					if row.CID == "500" {
						return row, sb.ErrDouyinCommentTargetPending
					}
				case "wrong-root":
					if row.CID == "600" {
						row.ReplyID = "420"
					}
				}
				return row, e
			}
			switch mode {
			case "account":
				l.web.identity = func(context.Context, string, func() error) (string, string, error) { return "notice", "other", nil }
			case "stale":
				q.Version = "stale"
			case "conflict":
				saved := l.web.notices
				l.web.notices = func(ctx context.Context, path string, in sb.DouyinNoticeRequest, guard func() error) (sb.DouyinNoticePage, error) {
					v, e := saved(ctx, path, in, guard)
					v.Items[0].Candidates[0].ID = "601"
					return v, e
				}
				r, e := lockedAction(t.Context(), l, request{Action: "notice-sync", Revision: q.Revision, MarkRead: true})
				if e != nil || r.(noticeList).Items[0].Check.State != "conflict" {
					t.Fatal(r, e)
				}
			case "rebind":
				for _, act := range []string{"notice-disable", "notice-enable"} {
					out, e := lockedAction(t.Context(), l, request{Action: act, Revision: q.Revision, MarkRead: true})
					if e != nil {
						t.Fatal(e)
					}
					q.Revision = out.(status).Revision
				}
			case "revoke":
				done := make(chan error, 1)
				go func() { _, e := lockedAction(t.Context(), l, q); done <- e }()
				select {
				case <-started:
				case <-time.After(3 * time.Second):
					t.Fatal("read did not start")
				}
				if _, e := lockedAction(t.Context(), l, request{Action: "authorize", Revision: q.Revision, Comments: false}); e != nil {
					t.Fatal(e)
				}
				select {
				case e := <-done:
					if !errors.Is(e, errSession) {
						t.Fatal(e)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("revocation did not cancel read")
				}
				return
			}
			out, e := lockedAction(t.Context(), l, q)
			switch mode {
			case "stale", "conflict", "rebind":
				if e == nil || calls != 0 {
					t.Fatal("stale ref read", out, e, calls)
				}
				return
			case "wrong-root", "account":
				if e == nil {
					t.Fatal("invalid proof", out)
				}
				return
			}
			want := map[string]string{"self": "target_unverified", "other": "direct_parent_not_self_child", "pending": "pending", "normal": "reply_to_self_child"}[mode]
			if e != nil || out.(noticeCheck).State != want {
				t.Fatal(out, e)
			}
			saved, e := lockedAction(t.Context(), l, request{Action: "notice-list", Revision: q.Revision})
			if e != nil {
				t.Fatal(e)
			}
			raw, _ := json.Marshal(saved)
			if strings.Contains(string(raw), "comment.parent_id") || strings.Contains(string(raw), "AuthorUID") || strings.Contains(string(raw), "傍晚六点") != (mode == "normal") {
				t.Fatal("visible proof", string(raw))
			}
		})
	}
}
