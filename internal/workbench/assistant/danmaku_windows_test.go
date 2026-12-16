package assistant

import (
	"context"
	"testing"
	"time"

	"wechat-bot/internal/workbench/bilicoord"
	"wechat-bot/internal/workbench/biliplatform"
)

type heldDM struct {
	simulatedAuto
	entered chan struct{}
	release chan struct{}
}

func (l *heldDM) Danmaku(ctx context.Context, mid, login, work, month string, from, until int64) (string, []biliplatform.Danmaku, bool, error) {
	close(l.entered)
	select {
	case <-l.release:
	case <-ctx.Done():
		return "", nil, false, ctx.Err()
	}
	return "777", []biliplatform.Danmaku{{ID: "dm:88:201", Text: "合成弹幕", Time: from}}, false, nil
}

func TestDMApprovalAndLease(t *testing.T) {
	base := t.TempDir()
	lib := &heldDM{entered: make(chan struct{}), release: make(chan struct{})}
	window := func() *reviewer { return &reviewer{New(base, "bilibili"), lib, t.Context()} }
	first, other := window(), window()
	q := reviewRequest{Account: "109", Login: "login"}
	in := dmRequest{Action: "preview", Month: "2024-01"}
	view, err := first.dmControl(t.Context(), lib, q, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Confirm = view.(map[string]string)["proof"]
	in.Action = "start"
	in.Month = "2024-02"
	if _, err = first.dmControl(t.Context(), lib, q, in); err == nil {
		t.Fatal("approval changed month")
	}
	in.Month = "2024-01"
	if _, err = first.dmControl(t.Context(), lib, q, in); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lib.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("scan not started")
	}
	if _, err = other.dmControl(t.Context(), lib, q, in); err == nil {
		t.Fatal("second worker")
	}
	job, e := other.dmStatus(q)
	if e != nil || job.State != "scanning" {
		t.Fatal(e, job)
	}
	if _, err = other.dmControl(t.Context(), lib, q, dmRequest{Action: "cancel", ID: "old"}); err == nil {
		t.Fatal("stale cancel")
	}
	if _, err = other.dmControl(t.Context(), lib, q, dmRequest{Action: "cancel", ID: job.ID}); err != nil {
		t.Fatal(err)
	}
	close(lib.release)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		job, err = other.dmStatus(q)
		if err != nil {
			t.Fatal(err)
		}
		if !job.active() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if job.State != "cancelled" || lib.posted.Load() != 0 {
		t.Fatal(job, lib.posted.Load())
	}
	if _, err = other.dmControl(t.Context(), lib, q, in); err == nil {
		t.Fatal("replayed confirmation")
	}
}

func TestDMInterruptedAndUnknown(t *testing.T) {
	base := t.TempDir()
	lib := &heldDM{}
	s := &reviewer{New(base, "bilibili"), lib, t.Context()}
	q := reviewRequest{Account: "109", Login: "login", Work: "BV1DEMO00001"}
	const id = "dm:88:201"
	var disk dmBatch
	if err := s.record(q.dmName(), &disk, func() error {
		disk = dmBatch{State: "liking", ID: "interrupted", Month: "2024-01", Total: 1}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	writer, err := bilicoord.Acquire(base, q.Account)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Reserve(q.Work, id, "like", true, 0); err != nil {
		t.Fatal(err)
	}
	writer.Close() // process exited during a write
	job, e := s.dmStatus(q)
	if e != nil || job.State != "partial" || job.Pending != 0 || job.Failed != 1 {
		t.Fatal(e, job)
	}
	work := dmWork{q: q, aid: "777", rows: []biliplatform.Danmaku{{ID: id, Text: "合成弹幕"}}}
	if _, err = s.likeDM(t.Context(), lib, work, "another", "", func() error { return nil }); err == nil || lib.posted.Load() != 0 {
		t.Fatal("retried uncertain write", err)
	}
	lease, err := bilicoord.Acquire(base, q.Account)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if _, err = lease.Reserve(q.Work, id, "like", true, time.Now().UnixMilli()+100); err == nil {
		t.Fatal("retried after fresh scan")
	}
	if _, err = lease.Reserve(q.Work, id, "reply", true, 0); err == nil {
		t.Fatal("accepted comment operation on danmaku")
	}
	if _, err = lease.Reserve(q.Work, "201", "like", true, 0); err != nil {
		t.Fatal("confused comment with danmaku", err)
	}
}
