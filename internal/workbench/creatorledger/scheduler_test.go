package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func scheduledLedger(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func seedInterrupted(t *testing.T, db *sql.DB, scope string) string {
	t.Helper()
	id := roundKey("synthetic", scope)
	if _, err := db.Exec("INSERT INTO round(id,scope,work,start,due,manual,state) VALUES(?,?,'work',1,2,1,'running')", id, scope); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO event(scope,work,id,root,text,author,time,seen,round,like_state,reply_state,operation,can_like,can_reply)
 VALUES(?,'work','1','1','','',1,1,?,'accepted','queued','original-job',1,1)`, scope, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSchedulerRecovery(t *testing.T) {
	ctx := t.Context()
	if dir := os.Getenv("AHS_CREATOR_SCHEDULER_CHILD"); dir != "" {
		db := scheduledLedger(t, dir)
		d := Driver{Advance: func(context.Context, Settings, Round) Result { t.Fatal("duplicate worker"); return Result{} }}
		if _, err := d.Tick(ctx, db, dir, "owner"); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	db := scheduledLedger(t, dir)
	id := seedInterrupted(t, db, "owner")
	calls := 0
	d := Driver{Advance: func(ctx context.Context, s Settings, r Round) Result {
		calls++
		if r.ID != id || len(r.Comments) != 1 || r.Comments[0].Operation != "original-job" || r.Comments[0].Like != "accepted" || r.Comments[0].Reply != "queued" {
			t.Fatal(r)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSchedulerRecovery$")
		cmd.Env = append(os.Environ(), "AHS_CREATOR_SCHEDULER_CHILD="+dir)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, out)
		}
		return Result{Err: errors.New("provider delay"), Backoff: time.Now().Add(2 * time.Minute)}
	}}
	next, err := d.Tick(ctx, db, dir, "owner")
	if err != nil || calls != 1 || !next.After(time.Now()) {
		t.Fatal(next, calls, err)
	}
	db.Close()
	reopened := scheduledLedger(t, dir)
	if _, err = d.Tick(ctx, reopened, dir, "owner"); err != nil || calls != 1 {
		t.Fatal("early retry", err, calls)
	}
	var saved int64
	var attempts int
	if err = reopened.QueryRow("SELECT next,attempts FROM round WHERE id=?", id).Scan(&saved, &attempts); err != nil || saved != next.Unix() || attempts != 0 {
		t.Fatal(saved, attempts, err)
	}
	if _, err = reopened.Exec("UPDATE round SET next=0 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	d.Advance = func(ctx context.Context, s Settings, r Round) Result {
		if err := ChangeState(ctx, reopened, "owner", id, "round-cancel"); err != nil {
			t.Fatal(err)
		}
		return Result{Err: errors.New("interrupted")}
	}
	if next, err = d.Tick(ctx, reopened, dir, "owner"); err != nil || !next.IsZero() {
		t.Fatal(next, err)
	}
	var status, like, reply, operation string
	err = reopened.QueryRow("SELECT r.state,e.like_state,e.reply_state,e.operation FROM round r JOIN event e ON e.round=r.id WHERE r.id=?", id).Scan(&status, &like, &reply, &operation)
	if err != nil || status != "cancelled" || like != "accepted" || reply != "uncertain" || operation != "original-job" {
		t.Fatal(status, like, reply, operation, err)
	}
}

func TestSchedulerProgressAndRetry(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	db := scheduledLedger(t, dir)
	id := seedInterrupted(t, db, "owner")
	now := time.Unix(1000, 0)
	r := Round{ID: id, Due: now.Unix(), Attempts: 1, Comments: []Comment{{Reply: "queued"}}}
	failure := errors.New("test")
	for _, tc := range []struct {
		result   Result
		attempts int
		delay    int64
	}{
		{Result{Err: failure, Paused: true}, 1, 0},
		{Result{Err: failure, NextWrite: now.Add(3400 * time.Millisecond)}, 0, 4},
		{Result{Err: failure, Progress: true}, 1, 60},
		{Result{Err: failure}, 2, 120},
	} {
		if _, err := db.Exec("UPDATE round SET state='running',attempts=1,next=0 WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		next, e := finish(ctx, db, "owner", r, tc.result, now)
		if e != nil {
			t.Fatal(e)
		}
		var attempts int
		if e = db.QueryRow("SELECT attempts FROM round WHERE id=?", id).Scan(&attempts); e != nil || attempts != tc.attempts {
			t.Fatal(e, attempts)
		}
		if tc.delay == 0 && !next.IsZero() || tc.delay > 0 && next.Unix() != now.Unix()+tc.delay {
			t.Fatal(next, tc)
		}
	}
}
