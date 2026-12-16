package douyindesktop

import (
	"context"
	"errors"
	"strings"
	"testing"

	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyincoord"
)

func TestPendingReviewObservationAndNote(t *testing.T) {
	l, q := interactionFixture(t)
	owner := l.session.Account
	ctx := t.Context()
	lease, e := l.coord.Acquire(owner, q.Work)
	if e != nil {
		t.Fatal(e)
	}
	if e = lease.Put(q.Comment, douyincoord.State{Like: "uncertain", Reply: "uncertain"}); e != nil {
		t.Fatal(e)
	}
	prior := lease.Get(q.Comment)
	lease.Close()
	l.web.like = nil
	l.web.reply = nil
	l.web.notices = nil
	l.web.identity = nil
	list := func() pendingDetail {
		t.Helper()
		v, e := lockedAction(ctx, l, request{Action: "pending", Revision: q.Revision})
		if e != nil {
			t.Fatal(e)
		}
		return v.(map[string]any)["details"].([]pendingDetail)[0]
	}
	item := list()
	run := func(action string) {
		t.Helper()
		q.Action, q.Version = action, item.Version
		v, e := lockedAction(ctx, l, q)
		if e != nil {
			t.Fatal(e)
		}
		item = v.(pendingDetail)
	}
	q.Note = "只存本机"
	run("note-receipt")
	if item.Note != q.Note || item.Checked != "" {
		t.Fatal(item)
	}
	if _, e = lockedAction(ctx, l, q); !errors.Is(e, errSkipped) {
		t.Fatal("old note version", e)
	}
	comments := l.web.comments
	l.web.comments = func(c context.Context, path string, p sb.DouyinCommentsRequest, guard func() error) (sb.DouyinCommentPage, error) {
		if p.RootCommentID == "" {
			return comments(c, path, p, guard)
		}
		if p.RootCommentID != q.Comment || p.CreatorAccount != owner || p.VideoID != q.Work {
			t.Fatal(p)
		}
		row := sb.DouyinComment{ID: "9001", RootCommentID: p.RootCommentID, DirectParent: "765", Ownership: "self"}
		if p.Cursor == "" {
			return sb.DouyinCommentPage{Comments: []sb.DouyinComment{row}, NextCursor: row.ID}, nil
		}
		if p.Cursor != "9001" {
			t.Fatal(p)
		}
		row.ID, row.DirectParent = "9002", q.Comment
		return sb.DouyinCommentPage{Comments: []sb.DouyinComment{row}, Complete: true}, nil
	}
	run("inspect-receipt")
	if !item.More || strings.Contains(item.Observation, "9001") || !strings.Contains(item.Observation, "未提供") {
		t.Fatal(item)
	}
	item = list()
	run("continue-receipt")
	if item.More || !strings.Contains(item.Observation, "9002") || item.Note != q.Note || item != list() {
		t.Fatal(item)
	}
	shared, e := l.coord.Read(owner, q.Work)
	if e != nil || shared[q.Comment] != prior {
		t.Fatal("receipt changed", shared, e)
	}
	l.web.comments = func(c context.Context, path string, p sb.DouyinCommentsRequest, guard func() error) (sb.DouyinCommentPage, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		next := l.session
		next.Comments = false
		if err := l.setSession(next); err != nil {
			t.Fatal(err)
		}
		return sb.DouyinCommentPage{}, guard()
	}
	q.Action, q.Version = "inspect-receipt", item.Version
	if _, e = lockedAction(ctx, l, q); !errors.Is(e, errSession) {
		t.Fatal("stale result", e)
	}
	q.Action, q.Revision = "pending", l.session.Revision
	if _, e = lockedAction(ctx, l, q); !errors.Is(e, errSession) {
		t.Fatal("revoked", e)
	}
}
