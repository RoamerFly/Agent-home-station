package bilidesktop

import (
	"errors"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/bilicoord"
)

func cleanupFixture(t *testing.T) (*Library, account, *cleanupTransport, *[]string) {
	t.Helper()
	l := New(t.TempDir(), func() error { return nil })
	t.Cleanup(l.Close)
	var log []string
	fake := &cleanupTransport{fixtureTransport: fixtureTransport{
		Record: func(s string) {
			if strings.HasPrefix(s, "REMOVE ") || strings.HasPrefix(s, "BLOCK ") {
				log = append(log, s)
			}
		},
		Fail: func() bool { return false },
	}}
	l.client.Transport = fake
	start, e := l.execute(t.Context(), query{Action: "login_begin"})
	if e != nil {
		t.Fatal(e)
	}
	_, e = l.execute(t.Context(), query{Action: "login_poll", LoginID: start.(map[string]any)["login_id"].(string)})
	if e != nil {
		t.Fatal(e)
	}
	a, e := l.session()
	if e != nil {
		t.Fatal(e)
	}
	return l, a, fake, &log
}

func selectedCleanup(t *testing.T, l *Library, a account, target string) cleanupInput {
	t.Helper()
	const work = "BV1DEMO00001"
	s, at, e := l.cleanupSource(t.Context(), a, work, true)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range s.rows(work) {
		if r.ID == target {
			return cleanupInput{Account: a.MID, Revision: a.Revision, Work: r.Work, Root: r.Root, Target: target, Author: r.UID, Request: "preview-request-01", Action: "delete", Proof: l.rowProof(a, r, at), Thread: len(r.Children) > 0}
		}
	}
	t.Fatal("missing target")
	return cleanupInput{}
}

func TestCleanupRechecks(t *testing.T) {
	for _, mode := range []string{"foreign", "author", "children", "unmarked", "badproof", "thread", "self", "stale", "lost", "retained", "slow", "success"} {
		t.Run(mode, func(t *testing.T) {
			l, a, f, log := cleanupFixture(t)
			ctx := t.Context()
			target := "201"
			if mode == "thread" {
				target = "202"
			}
			if mode == "self" {
				target = "203"
			}
			q := selectedCleanup(t, l, a, target)
			f.mode = mode
			switch mode {
			case "badproof":
				q.Proof = ""
			case "thread":
				q.Thread = false
				q.ByUID = true
			case "self":
				q.ByUID = true
			case "stale":
				time.Sleep(3 * time.Millisecond)
				_ = selectedCleanup(t, l, a, target)
			}
			if mode == "success" {
				if _, e := l.SyncVideos(ctx, a.MID, a.Revision); e != nil {
					t.Fatal(e)
				}
				if e := l.SyncComments(ctx, a.MID, a.Revision, q.Work); e != nil {
					t.Fatal(e)
				}
			}
			out, e := l.removeSelected(ctx, a, q)
			d, err := l.cleanupState(ctx, a.MID, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := d.Receipts[q.Work+"/"+target]
			switch mode {
			case "lost":
				if !errors.Is(e, errCleanupUnknown) || r.State != "unknown" {
					t.Fatal(e, r)
				}
				shared, err := bilicoord.Read(l.base, a.MID)
				if err != nil || shared.Get(q.Work, q.Target).Delete != "uncertain" {
					t.Fatal(shared, err)
				}
				_, _ = l.cleanupState(ctx, a.MID, func(d *cleanupData) error { d.Next = time.Time{}; return nil })
				if _, e = l.removeSelected(ctx, a, q); e == nil {
					t.Fatal("retried uncertain deletion")
				}
			case "slow":
				if e == nil || !strings.Contains(e.Error(), "429") || len(d.Receipts) > 0 {
					t.Fatal(e, d)
				}
			case "retained":
				if e != nil || object(out)["state"] != "unknown" || r.State != "accepted" {
					t.Fatal(out, e, r)
				}
			case "success":
				if e != nil || r.State != "verified" {
					t.Fatal(out, e, r)
				}
				db, e := l.open(ctx)
				if e != nil {
					t.Fatal(e)
				}
				defer db.Close()
				var snap bilibili.Snapshot
				if _, e = l.cache(ctx, db, a.MID, "comments", q.Work, &snap, false); e != nil || !snap.Deleted[q.Target] {
					t.Fatal(e, snap.Deleted)
				}
			default:
				if e == nil || len(*log) != 0 || len(d.Receipts) > 0 {
					t.Fatal(out, e, *log)
				}
				return
			}
			if len(*log) != 1 {
				t.Fatal(*log)
			}
		})
	}
}

func TestCleanupPausedAfterExit(t *testing.T) {
	l, a, _, log := cleanupFixture(t)
	ctx := t.Context()
	_, e := l.cleanupState(ctx, a.MID, func(d *cleanupData) error {
		d.Job = cleanupJob{ID: "synthetic-cleanup", Status: "running", Login: a.Revision}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	out, e := l.cleanupCommand(ctx, ctx, a, cleanupInput{Action: "job"})
	if e != nil || out.(cleanupJob).Status != "paused" || len(*log) != 0 {
		t.Fatal(e, out)
	}
}

func TestCleanupRequiresVerifiedReceipt(t *testing.T) {
	l, a, f, log := cleanupFixture(t)
	ctx := t.Context()
	job := "synthetic-cleanup"
	r := cleanupRow{Work: "BV1DEMO00001", Root: "201", ID: "201", UID: "302"}
	for _, mode := range []string{"accepted", "other", "unmarked"} {
		_, e := l.cleanupState(ctx, a.MID, func(d *cleanupData) error {
			d.Job = cleanupJob{ID: job, Status: "running", Login: a.Revision, Block: true, Phase: "block"}
			prior := cleanupReceipt{Job: job, UID: r.UID, State: "verified"}
			if mode == "other" {
				prior.Job = "other"
			}
			if mode == "accepted" {
				prior.State = "accepted"
			}
			d.Receipts[r.key()] = prior
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
		f.mode = mode
		result, e := l.cleanupWrite(ctx, a, r, job, false, true)
		if len(*log) > 0 || mode != "unmarked" && e == nil || mode == "unmarked" && (e != nil || result != "skipped") {
			t.Fatal(mode, result, e, *log)
		}
	}
}

func TestCleanupManualThreadConfirmation(t *testing.T) {
	l, a, _, log := cleanupFixture(t)
	ctx := t.Context()
	q := selectedCleanup(t, l, a, "202")
	if !q.Thread {
		t.Fatal("expected protected thread")
	}
	q.ByUID = true
	for _, page := range []cleanupInput{
		{Action: "comments", Work: q.Work, Page: 2, Size: 1},
		{Action: "thread", Work: q.Work, Root: q.Target, Page: 1, Size: 1},
	} {
		out, err := l.cleanupPage(ctx, a, page)
		if err != nil {
			t.Fatal(err)
		}
		rows := object(out)["replies"].([]map[string]any)
		if len(rows) != 1 || str(rows[0]["cleanup_proof"]) == "" {
			t.Fatal(rows)
		}
		if page.Root != "" && str(rows[0]["rpid_str"]) != "204" {
			t.Fatal(rows)
		}
	}
	out, err := l.removeSelected(ctx, a, q)
	if err != nil || object(out)["state"] != "accepted" || len(*log) != 1 {
		t.Fatal(err, out, *log)
	}
	lease, err := bilicoord.Acquire(l.base, a.MID)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if lease.Get(q.Work, q.Target).Delete != "accepted" {
		t.Fatal("missing shared deletion receipt")
	}
	if _, err = lease.Reserve(q.Work, q.Target, "delete", false, 0); err == nil {
		t.Fatal("repeat deletion was allowed")
	}
}
