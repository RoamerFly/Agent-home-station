package tooltask

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"wechat-bot/internal/pluginhost"
)

func synthetic(t *testing.T, plan Plan) (Service, Request) {
	t.Helper()
	store, err := pluginhost.OpenStore(t.TempDir(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	req := Request{Protocol: 1, Caller: "station", TaskID: "test-1", Tool: "demo", Operation: "demo.run", Action: "submit", Resources: []string{"input"}, Parameters: json.RawMessage(`{"range":10000000000000001,"page":10}`)}
	service := Service{Store: store, Caller: "station", Tool: "demo", Version: "1", Digest: "bytes-v1", ConfigRevision: "1", Resolve: func(r Request) (Plan, error) {
		plan.Effective = r.Parameters
		plan.Authorization = "grant-1"
		return plan, nil
	}}
	return service, req
}

func control(r Request, action string) Request {
	return Request{Protocol: r.Protocol, Caller: r.Caller, TaskID: r.TaskID, Tool: r.Tool, Action: action}
}

func TestCheckpointCancellationAndRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	started, resume := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s, r := synthetic(t, Plan{Check: func() bool { return true }, Execute: func(ctx context.Context, progress func(Progress) error) Outcome {
		if calls.Add(1) != 1 {
			return Outcome{ErrorCode: "unexpected_replay"}
		}
		p := Progress{Unit: "bytes", Processed: 10, Total: 40}
		if err := progress(p); err != nil {
			t.Error(err)
		}
		close(started)
		select {
		case <-resume:
		case <-ctx.Done():
			return Outcome{}
		}
		if err := progress(p); err != ErrCancelled {
			t.Errorf("missing cancellation: %v", err)
		}
		return Outcome{Progress: p, ErrorCode: "cancelled", Continuation: json.RawMessage(`{"offset":10}`)}
	}})
	done := make(chan Receipt, 1)
	go func() { done <- s.Run(ctx, r) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	status := s.Run(ctx, control(r, "status"))
	if status.Progress.Processed != 10 || status.State != "in_progress_or_unknown" || status.CancelRequested {
		t.Fatal(status)
	}
	retry := s.Run(ctx, r)
	if !retry.Reused || retry.State != status.State || calls.Load() != 1 {
		t.Fatal(retry)
	}
	requested := s.Run(ctx, control(r, "cancel"))
	if !requested.CancelRequested || requested.State == "cancelled" {
		t.Fatal(requested)
	}
	close(resume)
	got := <-done
	if got.State != "cancelled" || got.Progress.Processed != 10 || string(got.Continuation) != `{"offset":10}` {
		t.Fatal(got)
	}
	if got = s.Run(ctx, r); !got.Reused || got.State != "cancelled" || calls.Load() != 1 {
		t.Fatal(got)
	}
}

func TestAuthorizationAndReplay(t *testing.T) {
	ctx := context.Background()
	approved := true
	calls := 0
	s, r := synthetic(t, Plan{Check: func() bool { return approved }, Execute: func(context.Context, func(Progress) error) Outcome {
		calls++
		return Outcome{Progress: Progress{Unit: "items", Processed: 10, Total: 10}}
	}})
	if got := s.Run(ctx, r); got.State != "completed" || got.Reused {
		t.Fatal(got)
	}
	r.Parameters = json.RawMessage(`{"page":10,"range":10000000000000001}`)
	if got := s.Run(ctx, r); !got.Reused || got.State != "completed" {
		t.Fatal(got)
	}
	conflict := r
	conflict.Parameters = json.RawMessage(`{"page":10,"range":10000000000000000}`)
	if got := s.Run(ctx, conflict); got.ErrorCode != "task_conflict" {
		t.Fatal(got)
	}
	conflict = r
	conflict.Resources = []string{"other"}
	if got := s.Run(ctx, conflict); got.ErrorCode != "task_conflict" {
		t.Fatal(got)
	}
	next := s
	next.Digest = "bytes-v2"
	if got := next.Run(ctx, r); got.ErrorCode != "task_conflict" {
		t.Fatal(got)
	}
	approved = false
	for _, q := range []Request{r, control(r, "status"), control(r, "cancel")} {
		if got := s.Run(ctx, q); got.ErrorCode != "access_denied" || got.Effective != nil {
			t.Fatal(got)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestUnverifiedAndRevokedTasksNeverReplay(t *testing.T) {
	for _, test := range []string{"revoked", "regression", "missing_continuation", "invalid_hash"} {
		t.Run(test, func(t *testing.T) {
			calls, approved := 0, true
			s, r := synthetic(t, Plan{Check: func() bool { return approved }, Execute: func(ctx context.Context, progress func(Progress) error) Outcome {
				calls++
				p := Progress{Unit: "items", Processed: 1, Total: 2}
				if err := progress(p); err != nil {
					t.Fatal(err)
				}
				switch test {
				case "revoked":
					approved = false
					p.Processed = 2
				case "regression":
					p.Processed = 0
					return Outcome{Progress: p, ErrorCode: "failed"}
				case "invalid_hash":
					p.Processed = 2
					return Outcome{Progress: p, Artifacts: []Artifact{{Ref: "file", SHA256: "bad", Bytes: 10}}}
				}
				return Outcome{Progress: p}
			}})
			ctx := context.Background()
			got := s.Run(ctx, r)
			if test == "revoked" && got.ErrorCode != "access_denied" {
				t.Fatal(got)
			}
			approved = true
			if got = s.Run(ctx, r); got.State != "needs_review" || !got.Reused || calls != 1 {
				t.Fatal(got)
			}
		})
	}
}

func TestControlRequiresOriginalComponentBeforeResolving(t *testing.T) {
	ctx := t.Context()
	s, r := synthetic(t, Plan{Check: func() bool { return true }, Execute: func(context.Context, func(Progress) error) Outcome {
		return Outcome{Progress: Progress{Unit: "bytes", Processed: 5, Total: 10}, Continuation: json.RawMessage(`{"offset":5}`)}
	}})
	if got := s.Run(ctx, r); got.State != "partial" {
		t.Fatal(got)
	}
	for _, field := range []string{"program", "version", "configuration", "caller", "effective"} {
		next := s
		switch field {
		case "program":
			next.Digest = "different"
		case "version":
			next.Version = "2"
		case "configuration":
			next.ConfigRevision = "2"
		case "caller":
			next.Caller = "wechat"
		}
		resolved := false
		next.Resolve = func(req Request) (Plan, error) {
			resolved = true
			plan, err := s.Resolve(req)
			plan.Effective = json.RawMessage(`{"other":true}`)
			return plan, err
		}
		for _, action := range []string{"status", "cancel"} {
			q := control(r, action)
			q.Caller = next.Caller
			got := next.Run(ctx, q)
			if got.State != "rejected" || got.Effective != nil || got.Progress.Unit != "" || got.Continuation != nil || got.Artifacts != nil || resolved != (field == "effective") {
				t.Errorf("%s/%s returned data or touched unapproved resource: %+v resolved=%v", field, action, got, resolved)
			}
		}
	}
	if got := s.Run(ctx, control(r, "status")); got.State != "partial" || got.CancelRequested {
		t.Fatal(got)
	}
}

func TestChangedComponentCannotCancelPendingTask(t *testing.T) {
	s, r := synthetic(t, Plan{Check: func() bool { return true }, Execute: func(context.Context, func(Progress) error) Outcome { return Outcome{} }})
	args, _ := json.Marshal(r)
	j, _, err := s.Store.CreateComponentJob(t.Context(), s.Tool, pluginhost.Job{Version: s.Version, PackageDigest: s.Digest, ConfigRevision: s.ConfigRevision, Tool: r.Operation, Arguments: args, Context: pluginhost.Invocation{Account: s.Store.Account(), Thread: s.Caller, Requester: s.Caller, Purpose: r.Operation, RequestKey: r.TaskID, Authorization: "grant-1"}})
	if err != nil {
		t.Fatal(err)
	}
	next := s
	next.ConfigRevision = "2"
	got := next.Run(t.Context(), control(r, "cancel"))
	current, err := s.Store.Job(t.Context(), j.ID)
	if err != nil || current.State != "pending" || current.CancelRequested || got.State != "rejected" {
		t.Fatal("foreign cancellation", current.State, got, err)
	}
	if got := s.Run(t.Context(), control(r, "cancel")); got.State != "cancelled" || !got.CancelRequested {
		t.Fatal(got)
	}
}

func TestRejectAmbiguousTask(t *testing.T) {
	for _, raw := range []string{`{"caller":"wechat","caller":"station"}`, `{"parameters":{"length":20,"length":5}}`, `{"parameters":{"offset":0,"Offset":1}}`, `{"caller":"wechat","Caller":"station"}`} {
		var req Request
		if Decode([]byte(raw), &req) == nil {
			t.Error("ambiguous task accepted", raw)
		}
	}
}
