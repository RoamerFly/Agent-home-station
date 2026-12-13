package douyindesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbenchlink"
)

func TestDesktopProofAndGrants(t *testing.T) {
	root := t.TempDir()
	l, e := New(root)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	if second, err := New(root); err == nil {
		second.Close()
		t.Fatal("second writer admitted")
	}
	l.web = fixtureBrowser()
	ctx := t.Context()
	run := func(q request) any {
		t.Helper()
		out, e := l.handle(ctx, q)
		if e != nil {
			t.Fatal(q, e)
		}
		return out
	}
	reject := func(q request) {
		t.Helper()
		if _, err := l.handle(ctx, q); err == nil {
			t.Fatal("accepted", q)
		}
	}
	reject(request{Action: "begin"})
	started := run(request{Action: "begin", Approve: true}).(status)
	reject(request{Action: "confirm", Attempt: "stale"})
	run(request{Action: "cancel", Attempt: started.Attempt})
	started = run(request{Action: "begin", Approve: true}).(status)
	saved := run(request{Action: "confirm", Attempt: started.Attempt}).(status)
	if !saved.Works || saved.Comments || saved.Revision == "" {
		t.Fatal(saved)
	}
	q := request{Action: "read", Work: "7181234567890123456", Revision: saved.Revision, Mode: "sync"}
	reject(q)
	allowed := run(request{Action: "authorize", Revision: saved.Revision, Comments: true}).(status)
	reject(q)
	q.Revision = allowed.Revision
	for _, bad := range []request{
		{Work: "7191234567890123456"}, {Work: q.Work, Root: "1"}, {Work: q.Work, Cursor: "1"}, {Work: q.Work, Limit: -2},
	} {
		bad.Mode = "sync"
		bad.Action = "read"
		bad.Revision = q.Revision
		reject(bad)
	}
	page := run(q).(commentPage)
	if page.Next == "" || len(page.Items) != 1 {
		t.Fatal(page)
	}
	rootID := page.Items[0].ID
	thread := q
	thread.Root = rootID
	child := run(thread).(commentPage).Items[0]
	if owner, p, e := l.ResolveDraft(q.Revision, q.Work, rootID, child.ID); e != nil || owner != l.session.Account || p.Root != page.Items[0].Text || p.Message != child.Text || p.Author != child.Author {
		t.Fatal("wrong context")
	}
	if _, p, e := l.ResolveDraft(q.Revision, q.Work, rootID, rootID); e != nil || p.Root != "" || p.Message != page.Items[0].Text {
		t.Fatal("wrong parent")
	}
	for _, target := range [][4]string{{saved.Revision, q.Work, rootID, child.ID}, {q.Revision, "1", rootID, child.ID}, {q.Revision, q.Work, child.ID, child.ID}, {q.Revision, q.Work, rootID, "999"}} {
		if _, _, e := l.ResolveDraft(target[0], target[1], target[2], target[3]); e == nil {
			t.Fatal("invalid target", target)
		}
	}
	// A different live account and an invalid continuation cannot overwrite the last page.
	native := l.web
	l.web.works = func(context.Context, string, sb.DouyinCreatorWorksRequest, func() error) (sb.DouyinCreatorWorksPage, error) {
		return fixturePage("other", 0), nil
	}
	l.web.comments = func(context.Context, string, sb.DouyinCommentsRequest, func() error) (sb.DouyinCommentPage, error) {
		t.Fatal("read despite changed owner")
		return sb.DouyinCommentPage{}, nil
	}
	reject(q)
	reject(request{Revision: q.Revision, Action: "sync"})
	l.web = native
	l.web.comments = func(context.Context, string, sb.DouyinCommentsRequest, func() error) (sb.DouyinCommentPage, error) {
		return sb.DouyinCommentPage{Comments: []sb.DouyinComment{{ID: "100", RootCommentID: "bad"}}, Complete: true}, nil
	}
	reject(q)
	q.Mode = "local"
	if run(q).(commentPage).Next != page.Next {
		t.Fatal("cache lost")
	}
	for _, name := range []string{"session.bin", cacheName(l.session.Account), l.threadName(q.Work, "")} {
		path := filepath.Join(l.dir, name)
		data, e := os.ReadFile(path)
		if e != nil || bytes.Contains(data, []byte("合成甲")) || bytes.Contains(data, []byte("这里是哪里")) {
			t.Fatal("plaintext")
		}
		raw, e := workbenchlink.Protect(path, data, false)
		if e != nil || !json.Valid(raw) || bytes.Contains(raw, []byte("synthetic-private")) {
			t.Fatal("invalid cache or leaked media URL")
		}
	}
	l.BeforeChange = func() error { return errStorage }
	reject(request{Action: "authorize", Revision: q.Revision})
	if !l.session.Comments {
		t.Fatal("partial permission change")
	}
	l.BeforeChange = nil
	q.Revision = run(request{Action: "authorize", Revision: q.Revision}).(status).Revision
	if _, _, e := l.ResolveDraft(q.Revision, q.Work, rootID, child.ID); e == nil {
		t.Fatal("revoked access")
	}
	if _, e := l.ChatOwner(allowed.Revision); e == nil {
		t.Fatal("stale chat after revocation")
	}
	reject(q)
	reject(request{Action: "confirm", Revision: q.Revision, Attempt: started.Attempt})
	rec := httptest.NewRecorder()
	l.ServeHTTP(rec, httptest.NewRequest("POST", "/api/douyin", bytes.NewBufferString(`{"action":"status","profile":"outside"}`)))
	if rec.Code != 400 {
		t.Fatal(rec.Code)
	}
}

func TestCatalogContinuationProof(t *testing.T) {
	var c catalog
	first := fixturePage("account", 0)
	if e := c.add(first, true); e != nil || len(c.Works) != 1 || !c.More {
		t.Fatal(c, e)
	}
	second := fixturePage("account", 1)
	second.PageIDs = append(second.PageIDs, first.PageIDs[1])
	if !errors.Is(c.add(second, false), errPage) {
		t.Fatal("overlapping excluded row")
	}
	if !errors.Is(c.add(first, false), errPage) {
		t.Fatal("repeated page")
	}
}
