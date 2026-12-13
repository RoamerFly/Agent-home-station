package projecttask

import (
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/tooltask"
)

func TestGuardedFilePublication(t *testing.T) {
	owner, root := setupChanges(t)
	a := Access{Caller: "station", State: owner.State, Session: "local"}
	if err := a.Change("work", "", []string{"create", "read", "mkdir"}, false); err != nil {
		t.Fatal(err)
	}
	version := query(t, a, "server_status", map[string]any{}, "completed").Authorization
	req := changeRequest(a, "guarded", "server_write", map[string]any{"path": "test.bin", "content": "synthetic"})
	if _, err := a.GuardedChangeTask(t.Context(), req, version, "approved", nil); err == nil {
		t.Fatal("no confirmation")
	}
	confirm := func() error { return nil }
	if _, err := a.GuardedChangeTask(t.Context(), req, "", "approved", confirm); err == nil {
		t.Fatal("missing authorization")
	}
	bad := req
	bad.Operation = "server_delete"
	if _, err := a.GuardedChangeTask(t.Context(), bad, version, "approved", confirm); err == nil {
		t.Fatal("unexpected operation accepted")
	}
	calls := 0
	denied, err := a.GuardedChangeTask(t.Context(), req, version, "approved", func() error { calls++; return tooltask.ErrDenied })
	if err != nil || calls != 1 || denied.ErrorCode != "access_denied" {
		t.Fatal("unexpected denial", denied, err)
	}
	file := filepath.Join(root, "test.bin")
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("published before confirmation")
	}
	req.TaskID = "accepted"
	done, err := a.GuardedChangeTask(t.Context(), req, version, "approved", func() error { calls++; return nil })
	if err != nil || done.State != "completed" || calls != 2 {
		t.Fatal(done, err)
	}
	if _, err = a.VerifyChange(t.Context(), req, version, "approved", done); err != nil {
		t.Fatal(err)
	}
	repeated, err := a.GuardedChangeTask(t.Context(), req, version, "approved", func() error { t.Fatal("replayed"); return nil })
	if err != nil || !repeated.Reused {
		t.Fatal("duplicate", repeated, err)
	}
	forged := done
	forged.Progress.Processed++
	if _, err = a.VerifyChange(t.Context(), req, version, "approved", forged); err == nil {
		t.Fatal("forged receipt")
	}
	if err = os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = a.VerifyChange(t.Context(), req, version, "approved", done); err == nil {
		t.Fatal("changed file")
	}
	dir := changeRequest(a, "directory", "server_mkdir", map[string]any{"path": "forbidden"})
	_, err = a.GuardedChangeTask(t.Context(), dir, version, "approved", func() error {
		calls++
		// Even a positive decision must not outlive a registry change.
		if e := a.Change("work", "", nil, true); e != nil {
			t.Fatal(e)
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatal(err, calls)
	}
	if _, err = os.Stat(filepath.Join(root, "forbidden")); !os.IsNotExist(err) {
		t.Fatal("published after revocation")
	}
}
