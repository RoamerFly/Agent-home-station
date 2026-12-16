package creatorledger

import (
	"testing"
	"wechat-bot/internal/workbench/browsecache"
)

func TestBiliSnapshotTransaction(t *testing.T) {
	ctx := t.Context()
	db := scheduledLedger(t, t.TempDir())
	seedInterrupted(t, db, "owner")
	const scope, work = "owner", "work"
	if err := browsecache.Write(ctx, db, scope, "bili-comments", work, "", "original", 10); err != nil {
		t.Fatal(err)
	}
	assert := func(snapshot, state string) {
		t.Helper()
		var current, reply string
		if _, err := browsecache.Read(ctx, db, scope, "bili-comments", work, "", &current); err != nil || current != snapshot {
			t.Fatal(current, err)
		}
		if err := db.QueryRow("select reply_state from event where scope='owner' and work='work'").Scan(&reply); err != nil || reply != state {
			t.Fatal(reply, err)
		}
	}
	commit := func(obs BiliObservation) error { return CommitBiliScan(ctx, db, scope, work, obs) }
	if commit(BiliObservation{Snapshot: "old", Observed: 9, Closed: true}) == nil {
		t.Fatal("stale close accepted")
	}
	if commit(BiliObservation{Snapshot: "other", Observed: 11, Events: []Comment{{Work: "other", ID: "1"}}}) == nil {
		t.Fatal("wrong work admitted")
	}
	if _, err := db.Exec("CREATE TRIGGER stop_close BEFORE UPDATE ON event BEGIN SELECT RAISE(ABORT,'interrupted'); END"); err != nil {
		t.Fatal(err)
	}
	if commit(BiliObservation{Snapshot: "interrupted", Observed: 12, Closed: true}) == nil {
		t.Fatal("interrupted close accepted")
	}
	assert("original", "queued")
	if _, err := db.Exec("DROP TRIGGER stop_close"); err != nil {
		t.Fatal(err)
	}
	if err := commit(BiliObservation{Snapshot: "closed", Observed: 13, Closed: true}); err != nil {
		t.Fatal(err)
	}
	assert("closed", "comments_closed")
}
