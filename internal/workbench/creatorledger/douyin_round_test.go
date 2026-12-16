package creatorledger

import (
	"errors"
	"testing"
	"time"
)

func TestDouyinRoundIsolation(t *testing.T) {
	ctx := t.Context()
	db := scheduledLedger(t, t.TempDir())
	round := seedInterrupted(t, db, "owner")
	now := time.Unix(1800000000, 0)
	save := func(owner, content string) error {
		return SaveDouyinLocation(ctx, db, owner, round, "work", "day", content, now)
	}
	check := func(content string, resume bool) {
		t.Helper()
		got, more, err := DouyinLocation(ctx, db, "owner", round, "work", "day", now)
		if err != nil || got != content || more != resume {
			t.Fatal(got, more, err)
		}
	}
	check("", false)
	if err := save("owner", ""); err != nil {
		t.Fatal(err)
	}
	check("", true)
	if err := save("owner", "found"); err != nil {
		t.Fatal(err)
	}
	check("found", false)
	if _, _, err := DouyinLocation(ctx, db, "other", round, "work", "day", now); !errors.Is(err, ErrReplyChanged) {
		t.Fatal(err)
	}
	if err := save("other", "found"); !errors.Is(err, ErrReplyChanged) {
		t.Fatal(err)
	}
	if err := save("owner", ""); !errors.Is(err, ErrReplyChanged) {
		t.Fatal(err)
	}
	now = now.Add(19 * time.Minute)
	check("", false)
	if err := save("owner", "replacement"); err != nil {
		t.Fatal(err)
	}
	check("replacement", false)
	e := Comment{Work: "work", ID: "1", Root: "1"}
	if err := RecordDouyinTarget(ctx, db, "owner", round, e, "target", "new"); err != nil {
		t.Fatal(err)
	}
	if err := RecordDouyinTarget(ctx, db, "owner", round, e, "target", "old"); !errors.Is(err, ErrReplyChanged) {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE event SET draft='approved'"); err != nil {
		t.Fatal(err)
	}
	manual, _, err := DouyinReplyPermission(ctx, db, "owner", round, "work", "1", "original-job", "approved")
	if err != nil || !manual {
		t.Fatal(err)
	}
	if _, _, err := DouyinReplyPermission(ctx, db, "owner", round, "work", "1", "wrong", "approved"); err == nil {
		t.Fatal("wrong job")
	}
	if _, err := db.Exec("UPDATE round SET state='cancelled'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DouyinReplyPermission(ctx, db, "owner", round, "work", "1", "original-job", "approved"); err == nil {
		t.Fatal("cancelled")
	}
	if err := save("owner", "replacement"); !errors.Is(err, ErrReplyChanged) {
		t.Fatal(err)
	}
	if err := SkipComment(ctx, db, "owner", round, e); !errors.Is(err, ErrReplyChanged) {
		t.Fatal(err)
	}
}

func TestLateDraftRejection(t *testing.T) {
	for _, change := range []string{"UPDATE event SET round='new'", "UPDATE round SET state='cancelled'", "UPDATE event SET operation='new'", "UPDATE event SET text='edited'", "UPDATE event SET root='other'"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			db := scheduledLedger(t, t.TempDir())
			id := seedInterrupted(t, db, "owner")
			events := []Comment{{ID: "1", Work: "work", Operation: "original-job", Root: "1"}}
			err := PrepareDrafts(ctx, db, "owner", id, events, func(c Comment) (ReplyTarget, error) { return ReplyTarget{ID: c.ID}, nil }, func([]ReplyTarget) ([]ReplyDraft, error) {
				if _, err := db.Exec(change); err != nil {
					t.Fatal(err)
				}
				return []ReplyDraft{{ID: "1", Text: "late"}}, nil
			})
			if err == nil || events[0].Draft != "" {
				t.Fatal(err, events)
			}
			var text string
			if err := db.QueryRow("SELECT draft FROM event").Scan(&text); err != nil || text != "" {
				t.Fatal(text, err)
			}
		})
	}
}
