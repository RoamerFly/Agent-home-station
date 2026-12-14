package assistant

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbenchlink"
)

type sampleReview struct{}

func (sampleReview) Review(context.Context, string, string, string) (bilibili.ReviewSet, error) {
	return bilibili.ReviewSet{Checked: 1, Items: []bilibili.ReviewTarget{
		{ID: "11", Root: "11", Author: "guest", Text: "first"},
		{ID: "12", Root: "12", Author: "guest", Text: "second"},
	}}, nil
}
func (sampleReview) ReviewCurrent(context.Context, string, string, string, bilibili.ReviewSet) bool {
	return true
}

func TestDynamicReviewSnapshot(t *testing.T) {
	q := reviewRequest{Account: "101", Work: "dynamic-9007199254740993"}
	set := bilibili.ReviewSet{Snapshot: "comments", AID: "501", AreaType: "17", Description: "post"}
	original := q.reviewSnapshot(set)
	if original == set.Snapshot || q.target("1").valid() {
		t.Fatal("dynamic treated as video")
	}
	changed := set
	changed.Description = "updated"
	if original == q.reviewSnapshot(changed) {
		t.Fatal("post changed")
	}
	changed = set
	changed.AID = "502"
	if original == q.reviewSnapshot(changed) {
		t.Fatal("area changed")
	}
	changed = set
	changed.Snapshot = "new comments"
	if original == q.reviewSnapshot(changed) {
		t.Fatal("comments changed")
	}
}

func TestReviewLeaseAndSwitch(t *testing.T) {
	dir := t.TempDir()
	window := func() *reviewer {
		st := New(dir, "bilibili")
		st.ActiveAccount = func() (string, error) { return "109", nil }
		return &reviewer{st, sampleReview{}, t.Context()}
	}
	left, right := window(), window()
	var g workbenchlink.Grant
	var calls, standalone atomic.Int32
	var version atomic.Int32
	version.Store(1)
	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != workbenchlink.Path {
			standalone.Add(1)
			http.Error(w, "unexpected", 400)
			return
		}
		req, e := g.Read(r.Body)
		if e != nil {
			t.Error(e)
			return
		}
		reply := workbenchlink.Reply{Model: "station"}
		switch req.Operation {
		case "status":
		case "review-context":
			reply.Meter.StationRevision = "v1"
			if version.Load() != 1 {
				reply.Meter.StationRevision = "v2"
			}
			reply.Meter.PersonaVersion = "p"
		case "draft":
			if req.ExpectedStation != "v2" || req.ExpectedPersona != "p" || !req.Inherit {
				t.Error("missing pinned scope")
			}
			if calls.Add(1) == 1 {
				close(started)
				<-release
			}
			reply.Text = "late result"
		default:
			t.Error("unexpected request")
		}
		g.Write(w, req, reply)
	}))
	defer srv.Close()
	unblock := func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}
	defer unblock()
	var err error
	g, err = workbenchlink.Publish(dir, srv.Listener.Addr().(*net.TCPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := left.connect(t.Context(), settings{Options: Options{Source: "station", Inherit: true}}, false)
	if err != nil {
		t.Fatal(err)
	}
	q := reviewRequest{Action: "preview", Account: "109", Login: "login", Work: "BV1DEMO00001"}
	plan, err := left.handle(t.Context(), q)
	if err != nil || plan.Job.Total != 2 {
		t.Fatal(err)
	}
	version.Store(2)
	q.Action, q.Confirm = "start", plan.Proof
	if _, err := left.handle(t.Context(), q); !errors.Is(err, errReviewStale) {
		t.Fatal("changed model accepted", err)
	}
	q.Action = "preview"
	plan, err = left.handle(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	q.Action, q.Confirm = "start", plan.Proof
	begun, err := left.handle(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("draft never started")
	}
	if _, err := right.handle(t.Context(), q); !errors.Is(err, errReviewBusy) {
		t.Fatal("duplicate job", err)
	}
	if _, err := right.configure(settings{Options: Options{Revision: cfg.Revision, Source: "independent", Provider: "compatible", Base: srv.URL, Model: "local", Thinking: "off"}}, false); err != nil {
		t.Fatal(err)
	}
	unblock()
	deadline := time.Now().Add(4 * time.Second)
	for {
		j, err := right.status(q)
		if err != nil {
			t.Fatal(err)
		}
		if j.State != "running" {
			if j.State != "failed" || j.Processed != 0 {
				t.Fatal(j.State, j.Processed)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stale worker still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
	q.Action, q.Previous, q.Resume = "preview", begun.Job.ID, true
	if _, err := right.handle(t.Context(), q); !errors.Is(err, errReviewStale) {
		t.Fatalf("stale resume: %v", err)
	}
	if d, e := right.draft(q.target("11"), nil); e != nil || d.Text != "" || calls.Load() != 1 || standalone.Load() != 0 {
		t.Fatal("late reply, duplicated generation or fallback")
	}
}

func TestReviewAfterLostExecutor(t *testing.T) {
	s := New(t.TempDir(), "bilibili")
	r := reviewer{s, sampleReview{}, t.Context()}
	q := reviewRequest{Account: "109", Login: "login", Work: "BV1DEMO00001"}
	var disk reviewJob
	if err := s.record(q.name()+".bin", &disk, func() error {
		disk.ID, disk.State, disk.Processed = "abandoned", "running", 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	j, err := r.status(q)
	if err != nil || j.State != "interrupted" || j.Processed != 1 {
		t.Fatal(j, err)
	}
}
