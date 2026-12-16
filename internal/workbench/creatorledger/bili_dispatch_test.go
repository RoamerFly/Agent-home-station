package creatorledger

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestBiliDispatchWithdrawnWhileResolving(t *testing.T) {
	db := scheduledLedger(t, t.TempDir())
	id := seedInterrupted(t, db, "owner")
	if _, err := db.Exec("UPDATE event SET draft='approved',operation=''"); err != nil {
		t.Fatal(err)
	}
	var next time.Time
	denied := errors.New("withdrawn")
	calls := 0
	d := BiliDispatch{Allow: func(int64) error { return nil }, Pause: func() error { return nil }, Next: &next, Lock: new(sync.Mutex), Withdrawn: denied,
		Execute: func(action, text string, before func() error) (BiliReceipt, error) {
			calls++
			if action != "reply" || text != "approved" {
				t.Fatal(action, text)
			}
			if _, err := db.Exec("UPDATE round SET state='cancelled'"); err != nil {
				t.Fatal(err)
			}
			if err := before(); !errors.Is(err, denied) {
				t.Fatal(err)
			}
			return BiliReceipt{State: "not_submitted", Failure: denied.Error()}, nil
		}}
	for range 2 {
		if err := d.Run(t.Context(), db, "owner", id, Comment{Work: "work", ID: "1", Draft: "approved"}, "reply_state"); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 || !next.IsZero() {
		t.Fatal(calls, next)
	}
}
