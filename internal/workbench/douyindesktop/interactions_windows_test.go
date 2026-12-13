package douyindesktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyincoord"
)

func interactionFixture(t *testing.T) (*Library, request) {
	t.Helper()
	l, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	l.web = fixtureBrowser()
	run := func(q request) any {
		v, e := l.handle(t.Context(), q)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	started := run(request{Action: "begin", Approve: true}).(status)
	saved := run(request{Action: "confirm", Attempt: started.Attempt}).(status)
	grant := run(request{Action: "authorize", Revision: saved.Revision, Comments: true}).(status)
	const workID = "7181234567890123456"
	page := run(request{Action: "read", Mode: "sync", Work: workID, Revision: grant.Revision}).(commentPage)
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "author_1") {
		t.Fatal("private ID exposed")
	}
	row := page.Items[0]
	q := request{Action: "like", Revision: grant.Revision, Work: workID, Root: row.ID, Comment: row.ID, Proof: row.Proof, Confirm: true}
	if _, err := lockedAction(t.Context(), l, q); !errors.Is(err, errSession) {
		t.Fatal("missing grant", err)
	}
	both := run(request{Action: "interactions", Revision: grant.Revision, AllowLikes: true, AllowReplies: true}).(status)
	q.Revision = both.Revision
	return l, q
}

func lockedAction(ctx context.Context, l *Library, q request) (any, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.handle(ctx, q)
}

func TestDesktopUsesStationCommentReceipts(t *testing.T) {
	l, q := interactionFixture(t)
	owner := l.session.Account
	ctx := t.Context()
	set, err := l.Review(ctx, owner, q.Revision, q.Work)
	if err != nil || len(set.Items) != 1 {
		t.Fatal(err)
	}
	lease, e := l.coord.Acquire(owner, q.Work)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := lockedAction(ctx, l, q); !errors.Is(e, douyincoord.ErrBusy) {
		t.Fatal("lock bypass", e)
	}
	if e := lease.Put(q.Comment, douyincoord.State{Like: "unliked", ManualUnlike: true, Reply: "accepted", ReplyID: "987"}); e != nil {
		t.Fatal(e)
	}
	q.Version = lease.Get(q.Comment).Version
	lease.Close()
	if l.ReviewCurrent(ctx, owner, q.Revision, q.Work, set) {
		t.Fatal("stale batch")
	}
	likes, skips, e := l.LikeReview(ctx, owner, q.Revision, q.Work)
	if e != nil || len(likes.Items) != 0 || skips["manual"] != 1 {
		t.Fatal(likes, skips, e)
	}
	l.SavedDraft = func(string, string, string, string) (string, error) {
		t.Fatal("reopened blocked draft")
		return "", nil
	}
	q.Action = "reply"
	if _, e := lockedAction(ctx, l, q); !errors.Is(e, douyincoord.ErrDuplicate) {
		t.Fatal("station receipt ignored", e)
	}
	q.Action = "like"
	v, e := lockedAction(ctx, l, q)
	if e != nil || v.(interactionReceipt).Like != "liked" {
		t.Fatal(v, e)
	}
	shared, e := l.coord.Read(owner, q.Work)
	if e != nil || shared[q.Comment].ReplyID != "987" || shared[q.Comment].Like != "liked" || shared[q.Comment].ManualUnlike {
		t.Fatal(shared, e)
	}
}

func TestDesktopActionTargetAndDedup(t *testing.T) {
	l, q := interactionFixture(t)
	for _, change := range []func(*request){
		func(r *request) { r.Confirm = false }, func(r *request) { r.Proof = "stale" },
		func(r *request) { r.Root = "123" }, func(r *request) { r.Work = "7191234567890123456" },
		func(r *request) { r.Comment = "345" }, func(r *request) { r.Revision = "stale" },
	} {
		bad := q
		change(&bad)
		if _, err := lockedAction(t.Context(), l, bad); err == nil {
			t.Fatal("accepted changed request", bad)
		}
	}
	valid := l.web.works
	l.web.works = func(context.Context, string, sb.DouyinCreatorWorksRequest, func() error) (sb.DouyinCreatorWorksPage, error) {
		return fixturePage("合成乙", 0), nil
	}
	if _, err := lockedAction(t.Context(), l, q); !errors.Is(err, errTarget) {
		t.Fatal("owner mismatch", err)
	}
	l.web.works = valid
	v, err := lockedAction(t.Context(), l, q)
	if err != nil || v.(interactionReceipt).Like != "liked" {
		t.Fatal(v, err)
	}
	if _, err = lockedAction(t.Context(), l, q); err == nil {
		t.Fatal("replayed stale click")
	}
	q.Version = v.(interactionReceipt).Version
	q.Action, q.Draft = "reply", "v1"
	reads := 0
	l.SavedDraft = func(account, work, id, rev string) (string, error) {
		reads++
		if reads == 2 {
			return "changed", nil
		}
		return "edited reply", nil
	}
	if _, err = lockedAction(t.Context(), l, q); !errors.Is(err, errDraft) {
		t.Fatal("stale draft", err)
	}
	l.web.reply = func(ctx context.Context, _ string, req sb.DouyinInteractionRequest, guard func() error) (sb.DouyinInteractionResult, error) {
		if req.Text != "edited reply" || req.RootCommentID != "" || req.ExpectedAuthorID != "author_1" || req.CommentID != q.Comment || req.CreatorAccount != "合成甲" {
			t.Fatal("wrong target")
		}
		if e := req.BeforeSubmit(ctx); e != nil {
			return sb.DouyinInteractionResult{}, e
		}
		_, book, e := l.interactions(q.Work)
		if e != nil || book[q.Comment].Current.Reply != "uncertain" {
			t.Fatal("missing durable intent")
		}
		return sb.DouyinInteractionResult{State: sb.DouyinInteractionApplied, Code: "applied"}, nil
	}
	v, err = lockedAction(t.Context(), l, q)
	if err != nil || v.(interactionReceipt).Reply != "uncertain" || v.(interactionReceipt).Like != "liked" {
		t.Fatal(v, err)
	}
	q.Version = v.(interactionReceipt).Version
	if _, err = lockedAction(t.Context(), l, q); !errors.Is(err, errPending) {
		t.Fatal("unknown delivery retried", err)
	}
}

func TestReviewedReplyRequiresUniqueReceipt(t *testing.T) {
	l, q := interactionFixture(t)
	ctx := t.Context()
	owner := l.session.Account
	initial, err := l.Review(ctx, owner, q.Revision, q.Work)
	if err != nil || len(initial.Items) != 1 {
		t.Fatal(initial, err)
	}
	if _, err = lockedAction(ctx, l, request{Revision: q.Revision, Action: "read", Work: q.Work, Root: q.Comment, Mode: "sync"}); err != nil {
		t.Fatal(err)
	}
	if l.ReviewCurrent(ctx, owner, q.Revision, q.Work, initial) {
		t.Fatal("stale review")
	}
	set, err := l.Review(ctx, owner, q.Revision, q.Work)
	if err != nil || len(set.Items) != 2 || set.Items[1].Root != q.Comment || set.Items[1].RootText != set.Items[0].Text {
		t.Fatal(err, set)
	}
	l.SavedDraft = func(account, work, id, rev string) (string, error) { return "reply" + id, nil }
	l.web.reply = func(ctx context.Context, _ string, r sb.DouyinInteractionRequest, _ func() error) (sb.DouyinInteractionResult, error) {
		if e := r.BeforeSubmit(ctx); e != nil {
			return sb.DouyinInteractionResult{}, e
		}
		return sb.DouyinInteractionResult{State: "applied", Code: "applied", RemoteID: "777"}, nil
	}
	for i, want := range []string{"accepted", "uncertain"} {
		state, remote, e := l.SubmitReviewed(ctx, owner, q.Revision, q.Work, set.Items[i], "v1", func(context.Context) error { return nil })
		if e != nil || state != want || (i == 0) != (remote == "777") {
			t.Fatal(i, state, remote, e)
		}
	}
	remaining, err := l.Review(ctx, owner, q.Revision, q.Work)
	if err != nil || len(remaining.Items) != 0 {
		t.Fatal("previous replies were included", err)
	}
}

func TestDesktopInteractionRevokeDuringSubmission(t *testing.T) {
	l, q := interactionFixture(t)
	ready := make(chan struct{})
	l.web.like = func(ctx context.Context, _ string, req sb.DouyinCommentLikeRequest, guard func() error) (sb.DouyinCommentLikeResult, error) {
		err := req.BeforeSubmit(ctx)
		close(ready)
		if err != nil {
			return sb.DouyinCommentLikeResult{}, err
		}
		<-ctx.Done()
		return sb.DouyinCommentLikeResult{}, guard()
	}
	done := make(chan error, 1)
	go func() { _, err := lockedAction(t.Context(), l, q); done <- err }()
	<-ready
	if _, err := lockedAction(t.Context(), l, q); !errors.Is(err, errPreviewBusy) {
		t.Fatal("second writer admitted", err)
	}
	if _, err := lockedAction(t.Context(), l, request{Action: "authorize", Revision: q.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errSession) {
		t.Fatal(err)
	}
	_, book, err := l.interactions(q.Work)
	if err != nil || book[q.Comment].Current.Like != "uncertain" || l.status().Likes || l.status().Replies {
		t.Fatal("lost intent or grant")
	}
}
