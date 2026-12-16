package projecttask

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/tooltask"
)

func TestDigestCancellationAndReceiptVerification(t *testing.T) {
	name := filepath.Join(t.TempDir(), "测试.bin")
	if err := os.WriteFile(name, make([]byte, 3<<20), 0600); err != nil {
		t.Fatal(err)
	}
	input, err := localinput.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if err = os.WriteFile(name, []byte("changed"), 0600); err == nil {
		t.Fatal("selected file was writable")
	}
	req := tooltask.Request{Tool: ID, Operation: "project.digest", Resources: []string{"input"}, Parameters: json.RawMessage(`{"offset":7,"page_bytes":2100000}`)}
	plan, err := ResolveDigest(input, func() bool { return true }, req)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.Execute(context.Background(), func(p tooltask.Progress) error {
		if p.Processed > 0 {
			return tooltask.ErrCancelled
		}
		return nil
	})
	if got.ErrorCode != "cancelled" || got.Progress.Processed != 1<<20 || len(got.Continuation) == 0 {
		t.Fatal(got)
	}
	full := plan.Execute(context.Background(), func(tooltask.Progress) error { return nil })
	receipt := tooltask.Receipt{Operation: req.Operation, Effective: plan.Effective, State: "partial", Outcome: full}
	if err = VerifyDigest(input, req, receipt); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"progress", "params", "continuation", "artifact"} {
		bad := receipt
		switch change {
		case "progress":
			bad.Progress.Processed--
		case "params":
			bad.Effective = json.RawMessage(`{}`)
		case "continuation":
			bad.Continuation = json.RawMessage(`{"offset":1}`)
		case "artifact":
			bad.Artifacts = []tooltask.Artifact{{Ref: "input", Bytes: bad.Progress.Processed, SHA256: "incorrect"}}
		}
		if err = VerifyDigest(input, req, bad); err == nil {
			t.Error("accepted changed", change)
		}
	}
	for _, raw := range []string{`{"offset":-1}`, `{"length":3145729}`, `{"page_bytes":0}`, `{"timeout_ms":-5}`, `{"filename":"outside"}`} {
		req.Parameters = json.RawMessage(raw)
		if _, err := ResolveDigest(input, func() bool { return true }, req); err == nil {
			t.Error("accepted", raw)
		}
	}
}
