package creatorledger

import (
	"errors"
	"testing"
)

func TestDouyinBoundReceipt(t *testing.T) {
	ctx := t.Context()
	db := scheduledLedger(t, t.TempDir())
	round := seedInterrupted(t, db, "owner")
	reset := func() {
		if _, err := db.Exec("UPDATE event SET operation='',draft='proposed',reply_state='queued'"); err != nil {
			t.Fatal(err)
		}
	}
	reset()
	e := Comment{Work: "work", ID: "1", Operation: "job-A", Draft: "proposed"}
	bind := func(r string, e Comment) error { return BindDouyinReply(ctx, db, "owner", r, e) }
	reject := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrReplyChanged) {
			t.Fatal(err)
		}
	}
	reject(bind("older", e))
	for range 2 {
		if err := bind(round, e); err != nil {
			t.Fatal(err)
		}
	}
	other := e
	other.Operation = "job-B"
	reject(bind(round, other))
	settle := func(r string, e Comment) error { return SettleDouyinReply(ctx, db, "owner", r, e, "accepted") }
	reject(settle(round, other))
	reject(settle("older", e))
	if err := settle(round, e); err != nil {
		t.Fatal(err)
	}
	reject(settle(round, e))
	reset()
	if err := MatchDouyinReply(ctx, db, "owner", round, e, "previous", "original"); err != nil {
		t.Fatal(err)
	}
	var text, op, state string
	if err := db.QueryRow("SELECT draft,operation,reply_state FROM event").Scan(&text, &op, &state); err != nil || text != "original" || op != "previous" || state != "accepted" {
		t.Fatal(text, op, state, err)
	}
}
