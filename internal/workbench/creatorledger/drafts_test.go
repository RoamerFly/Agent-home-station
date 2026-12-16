package creatorledger

import "testing"

func TestDraftBatchConflict(t *testing.T) {
	db := scheduledLedger(t, t.TempDir())
	round := seedInterrupted(t, db, "owner")
	if _, err := db.Exec(`INSERT INTO event(scope,work,id,root,text,author,time,seen,round,like_state,reply_state,operation,can_like,can_reply)
 VALUES('owner','work','2','2','','',1,1,?,'accepted','queued','original-job',1,1)`, round); err != nil {
		t.Fatal(err)
	}
	events := []Comment{{ID: "1", Work: "work", Root: "1", Operation: "original-job"}, {ID: "2", Work: "work", Root: "2", Operation: "original-job"}}
	resolve := func(c Comment) (ReplyTarget, error) { return ReplyTarget{ID: c.ID}, nil }
	err := PrepareDrafts(t.Context(), db, "owner", round, events, resolve, func([]ReplyTarget) ([]ReplyDraft, error) {
		_, err := db.Exec(`UPDATE event SET draft='manual' WHERE id='2'`)
		if err != nil {
			t.Fatal(err)
		}
		return []ReplyDraft{{ID: "1", Text: "first"}}, nil
	})
	if err == nil || events[0].Draft != "" {
		t.Fatal("stale batch accepted")
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM event WHERE reply_state='queued' AND ((id='1' AND draft='') OR (id='2' AND draft='manual'))`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	events[1].Draft = "manual"
	err = PrepareDrafts(t.Context(), db, "owner", round, events, resolve, func(q []ReplyTarget) ([]ReplyDraft, error) {
		if len(q) != 1 || q[0].ID != "1" {
			t.Fatal(q)
		}
		return []ReplyDraft{{ID: "1", Text: "retry"}}, nil
	})
	if err != nil || events[0].Draft != "retry" || events[1].Draft != "manual" {
		t.Fatal(events, err)
	}
}
