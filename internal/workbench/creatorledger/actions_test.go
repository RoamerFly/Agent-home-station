package creatorledger

import (
	"context"
	"testing"
	"time"
)

func TestReceiptBeforeDraft(t *testing.T) {
	ctx := t.Context()
	db := scheduledLedger(t, t.TempDir())
	id := seedInterrupted(t, db, "owner")
	if _, e := db.Exec("UPDATE event SET operation='',like_state='queued'"); e != nil {
		t.Fatal(e)
	}
	r := Round{ID: id, Manual: true}
	if e := LoadComments(ctx, db, "owner", &r); e != nil {
		t.Fatal(e)
	}
	ops := BiliActions{
		Prior: func(work, target string) (string, string) {
			if work != "work" || target != "1" {
				t.Fatal(work, target)
			}
			return "manual_unliked", "uncertain"
		},
		Draft:        func(context.Context, string, []Comment) error { t.Fatal("created another draft"); return nil },
		Perform:      func(Comment, string) error { t.Fatal("repeated platform write"); return nil },
		AllowReplies: func(int64) error { t.Fatal("requested unnecessary access"); return nil },
	}
	if e := ops.Process(ctx, db, "owner", r, Settings{}); e != nil {
		t.Fatal(e)
	}
	if e := LoadComments(ctx, db, "owner", &r); e != nil {
		t.Fatal(e)
	}
	if r.Comments[0].Like != "manual_unliked" || r.Comments[0].Reply != "uncertain" {
		t.Fatal(r)
	}
}

func TestExistingJobSurvivesMissingNotice(t *testing.T) {
	ctx := t.Context()
	db := scheduledLedger(t, t.TempDir())
	id := seedInterrupted(t, db, "owner")
	if _, e := db.Exec("UPDATE event SET like_state='queued'"); e != nil {
		t.Fatal(e)
	}
	r := Round{ID: id}
	if e := LoadComments(ctx, db, "owner", &r); e != nil {
		t.Fatal(e)
	}
	groups := Actions(r, Settings{Likes: true}, time.Now())
	if len(groups) != 1 || len(groups[0].Items) != 1 {
		t.Fatal(groups)
	}
	a := groups[0].Items[0]
	if !a.CheckJob || a.Reply || !a.Like {
		t.Fatal(a)
	}
	if e := SkipComment(ctx, db, "owner", a.Event); e != nil {
		t.Fatal(e)
	}
	if e := LoadComments(ctx, db, "owner", &r); e != nil {
		t.Fatal(e)
	}
	e := r.Comments[0]
	if e.Like != "skipped" || e.Reply != "queued" || e.Operation != "original-job" {
		t.Fatal(r)
	}
}

func TestCheckActionDoesNotExtendManualPermission(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if CheckAction(ctx, nil, "owner", true, "like_state", 0) != context.Canceled {
		t.Fatal("cancelled action allowed")
	}
	if CheckAction(t.Context(), nil, "owner", true, "unexpected", 0) == nil {
		t.Fatal("invalid action allowed")
	}
	if err := CheckAction(t.Context(), nil, "owner", true, "reply_state", 0); err != nil {
		t.Fatal(err)
	}
}
