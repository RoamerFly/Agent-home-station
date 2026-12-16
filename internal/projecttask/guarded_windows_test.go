package projecttask

import (
	"bytes"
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

func TestGuardedPermanentScope(t *testing.T) {
	owner, root := setupPermanent(t)
	fillTree(t, root)
	a := Access{State: owner.State, Caller: "station", Session: "cli-guard"}
	for _, tc := range []struct {
		id  string
		ops []string
		ok  bool
	}{
		{"legacy", []string{"delete", "recursive", "permanent"}, false},
		{"recoverable", []string{"delete_directory", "recursive"}, false},
		{"file", []string{"permanent_file", "recursive"}, false},
		{"empty", []string{"permanent_directory", "recursive"}, false},
		{"tree", []string{"permanent_directory", "permanent_recursive"}, true},
	} {
		rights := append([]string{"read", "list"}, tc.ops...)
		if e := owner.Change("work", root, rights, false); e != nil {
			t.Fatal(e)
		}
		if e := a.Change("work", "", rights, false); e != nil {
			t.Fatal(e)
		}
		v := query(t, a, "server_status", map[string]any{}, "completed").Authorization
		preview := map[string]any{"path": "目录", "directory": treeSpec{true, 5}, "expected_sha256": sumBytes(nil), "permanent": true, "confirmation": sumBytes(nil)}
		if tc.ok || tc.id == "legacy" {
			preview = previewPermanent(t, a, "目录", false, true)
		} else {
			query(t, a, "server_delete_preview", map[string]any{"path": "目录", "permanent": true, "recursive": true}, "access_denied")
		}
		req := permanentRequest(a, tc.id, preview)
		n, release := 0, 0
		result, e := a.GuardedChangeSteps(t.Context(), req, v, "binary", func() error { n++; return nil }, func() { release++ })
		if e != nil || n != release || tc.ok != (result.State == "completed") || tc.ok && n != len(result.Manifest)+1 || !tc.ok && (n != 0 || result.ErrorCode != "access_denied") {
			t.Fatal(tc.id, n, release, e, result)
		}
		if tc.ok {
			if _, e := a.VerifyChange(t.Context(), req, v, "binary", result); e != nil {
				t.Fatal(e)
			}
			result.Manifest[0].Path = "forged"
			if _, e := a.VerifyChange(t.Context(), req, v, "binary", result); e == nil {
				t.Fatal("accepted forged manifest")
			}
		}
	}
}

func TestGuardedTreeScope(t *testing.T) {
	owner, root := setupTree(t)
	preview := treePreview(t, owner, false)
	a := Access{State: owner.State, Caller: "station", Session: "cli-guard"}
	for _, right := range []string{"delete", "delete_file", "delete_directory"} {
		rights := []string{"list", "read", right}
		if e := owner.Change("work", root, rights, false); e != nil {
			t.Fatal(e)
		}
		if e := a.Change("work", "", rights, false); e != nil {
			t.Fatal(e)
		}
		v := query(t, a, "server_status", map[string]any{}, "completed").Authorization
		if right == "delete_directory" {
			preview = treePreview(t, a, false)
		}
		req := treeRequest(a, "test-"+right, "", preview)
		confirmed := false
		r, e := a.GuardedChangeTask(t.Context(), req, v, "binary", func() error { confirmed = true; return nil })
		want := right == "delete_directory"
		if e != nil || confirmed != want || (r.State == "completed") != want {
			t.Fatal(right, r, e)
		}
		if _, e := os.Stat(filepath.Join(root, "目录")); os.IsNotExist(e) != want {
			t.Fatal(right, e)
		}
	}
}

func TestGuardedRecycle(t *testing.T) {
	owner, root := recycleSetup(t)
	a := Access{Caller: "station", Session: "cli-guard", State: owner.State}
	if err := owner.Change("work", root, []string{"read", "list", "delete_file", "restore_file"}, false); err != nil {
		t.Fatal(err)
	}
	if err := a.Change("work", "", []string{"read", "list", "delete_file", "restore_file"}, false); err != nil {
		t.Fatal(err)
	}
	v := query(t, a, "server_status", map[string]any{}, "completed").Authorization
	data := []byte("synthetic-file")
	file := filepath.Join(root, "file")
	writeSample(t, file, data)
	const exe = "binary"
	req := recycleReq(a, "remove", "file", sumBytes(data), "")
	for _, extra := range []string{"directory", "permanent", "confirmation"} {
		bad := changeRequest(a, "wide", "server_delete", map[string]any{"path": "file", "expected_sha256": sumBytes(data), extra: true})
		if _, _, e := FileChangeKey(bad); e == nil {
			t.Fatal("wide key", extra)
		}
		if _, e := a.GuardedChangeTask(t.Context(), bad, v, exe, func() error { t.Fatal("wide request"); return nil }); e == nil {
			t.Fatal("accepted wide request", extra)
		}
	}
	key, _, e := FileChangeKey(req)
	later := req
	later.TaskID = "different"
	again, _, e2 := FileChangeKey(later)
	if e != nil || e2 != nil || key != again {
		t.Fatal("self-referential deletion key")
	}
	calls := 0
	confirm := func() error { calls++; return nil }
	drop, e := a.GuardedChangeTask(t.Context(), req, v, exe, confirm)
	if e != nil || drop.State != "completed" || calls != 1 {
		t.Fatal(e, drop)
	}
	if _, e = a.VerifyChange(t.Context(), req, v, exe, drop); e != nil {
		t.Fatal(e)
	}
	old, e := a.InspectTrash(t.Context(), req.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	backup := filepath.Join(a.State, old.Copy)
	if e = os.WriteFile(backup, bytes.Repeat([]byte("x"), len(data)), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = a.VerifyChange(t.Context(), req, v, exe, drop); e == nil {
		t.Fatal("accepted changed backup")
	}
	restore := recycleReq(a, "restore", "file", sumBytes(data), req.TaskID)
	result, e := a.GuardedChangeTask(t.Context(), restore, v, exe, confirm)
	if e != nil || result.State == "completed" || calls != 1 {
		t.Fatal("bad backup restored", result, e)
	}
	if _, e = os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("changed backup published")
	}
}
