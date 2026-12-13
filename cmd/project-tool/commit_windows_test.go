package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

// A pipe closed by the parent, a pre-sent fake confirmation or a different
// task's decision must never be sufficient for publication.
func TestStationCommitDeniesMissingOrWrongAnswer(t *testing.T) {
	root := t.TempDir()
	owner := projecttask.Access{Caller: "local-owner", State: t.TempDir()}
	caller := projecttask.Access{Caller: "station", Session: "test", State: owner.State}
	if err := owner.Change("projects", root, []string{"create"}, false); err != nil {
		t.Fatal(err)
	}
	if err := caller.Change("projects", "", []string{"create"}, false); err != nil {
		t.Fatal(err)
	}
	req := tooltask.Request{Protocol: 1, Caller: "station", Tool: projecttask.ID, Action: "query", Operation: "server_status", TaskID: "status", Parameters: json.RawMessage("{}")}
	version := caller.Query(t.Context(), req).Authorization
	if version == "" {
		t.Fatal("no authorization")
	}
	req.Action, req.Operation, req.Resources = "submit", "server_write", []string{"projects"}
	req.Parameters = json.RawMessage(`{"path":"never.txt","content":"synthetic"}`)
	for _, id := range []string{"closed", "wrong"} {
		req.TaskID = id
		var in, out bytes.Buffer
		if err := json.NewEncoder(&in).Encode(req); err != nil {
			t.Fatal(err)
		}
		if id == "wrong" {
			in.WriteString(`{"commit_task":"wrong","nonce":"stale"}`)
		}
		if err := runTask(t.Context(), caller.Caller, "", caller.State, caller.Session, version, &in, &out, true); err != nil {
			t.Fatal(err)
		}
		d := json.NewDecoder(&out)
		var challenge projecttask.CommitChallenge
		var receipt tooltask.Receipt
		if d.Decode(&challenge) != nil || challenge.TaskID != id || challenge.Nonce == "" || d.Decode(&receipt) != nil || receipt.ErrorCode != "access_denied" || d.Decode(&receipt) != io.EOF {
			t.Fatal("missing challenge or rejection", challenge, receipt)
		}
		if _, err := os.Stat(filepath.Join(root, "never.txt")); !os.IsNotExist(err) {
			t.Fatal("published without confirmation", err)
		}
	}
	// The standalone invocation keeps its single request / receipt format.
	req.TaskID = "standalone"
	req.Caller = owner.Caller
	req.Parameters = json.RawMessage(`{"path":"standalone.txt","content":"direct"}`)
	data, _ := json.Marshal(req)
	var out bytes.Buffer
	if err := run(t.Context(), owner.Caller, "", owner.State, "", "", bytes.NewReader(data), &out); err != nil {
		t.Fatal(err)
	}
	var result tooltask.Receipt
	if json.Unmarshal(out.Bytes(), &result) != nil || result.State != "completed" {
		t.Fatal(out.String())
	}
	if b, err := os.ReadFile(filepath.Join(root, "standalone.txt")); err != nil || string(b) != "direct" {
		t.Fatal(err)
	}
}
