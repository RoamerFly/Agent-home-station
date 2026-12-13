package projecttask

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"wechat-bot/internal/tooltask"
)

func recycleSetup(t *testing.T) (Access, string) {
	t.Helper()
	a, root := setupChanges(t)
	if e := a.Change("work", root, []string{"read", "list", "delete", "restore"}, false); e != nil {
		t.Fatal(e)
	}
	return a, root
}

func recycleReq(a Access, id, name, hash, restore string) tooltask.Request {
	p := map[string]string{"path": name, "expected_sha256": hash}
	if restore != "" {
		p["restore_id"] = restore
		return changeRequest(a, id, "server_restore", p)
	}
	return changeRequest(a, id, "server_delete", p)
}

func TestRecycleRoundTrip(t *testing.T) {
	for _, n := range []int{0, 2300001} {
		a, root := recycleSetup(t)
		data := bytes.Repeat([]byte{0, 255, 1}, n)
		name := "中文/资料.bin"
		file := filepath.Join(root, filepath.FromSlash(name))
		if e := os.Mkdir(filepath.Dir(file), 0700); e != nil {
			t.Fatal(e)
		}
		writeSample(t, file, data)
		digest := sumBytes(data)
		req := recycleReq(a, "drop", name, digest, "")
		runChange(t, a, recycleReq(a, "stale", name, sumBytes([]byte("other")), ""), "resource_changed")
		r := runChange(t, a, req, "completed")
		var p changeSpec
		if json.Unmarshal(r.Effective, &p) != nil || p.RestoreID != "drop" || len(r.Artifacts) != 1 || r.Artifacts[0].SHA256 != digest || r.Artifacts[0].Bytes != int64(len(data)) {
			t.Fatal(r)
		}
		if files, e := os.ReadDir(filepath.Dir(file)); e != nil || len(files) != 0 {
			t.Fatal(e, files)
		}
		runChange(t, a, recycleReq(a, "different", "different", digest, p.RestoreID), "access_denied")
		writeSample(t, file, []byte("other"))
		if !runChange(t, a, req, "completed").Reused {
			t.Fatal("replayed deletion")
		}
		runChange(t, a, recycleReq(a, "collision", name, digest, p.RestoreID), "already_exists")
		if b, e := os.ReadFile(file); e != nil || string(b) != "other" {
			t.Fatal("conflict lost")
		}
		if e := os.Rename(file, file+".other"); e != nil {
			t.Fatal(e)
		}
		restore := recycleReq(a, "restore", name, digest, p.RestoreID)
		runChange(t, a, restore, "completed")
		if b, e := os.ReadFile(file); e != nil || !bytes.Equal(data, b) {
			t.Fatal("restore mismatch", e)
		}
		if e := os.Rename(file, file+".ok"); e != nil {
			t.Fatal(e)
		}
		if !runChange(t, a, restore, "completed").Reused {
			t.Fatal("replayed restore")
		}
		runChange(t, a, recycleReq(a, "again", name, digest, p.RestoreID), "not_found")
		if _, e := os.Stat(file); !os.IsNotExist(e) {
			t.Fatal("recreated after restore")
		}
	}
}

func TestRecycleGrants(t *testing.T) {
	a, root := recycleSetup(t)
	file := filepath.Join(root, "file")
	data := []byte("private data")
	writeSample(t, file, data)
	app := Access{a.State, "wechat", "one"}
	other := Access{a.State, "wechat", "two"}
	for _, rights := range [][]string{{"read"}, {"delete"}, {"read", "restore"}} {
		if e := app.Change("work", "", rights, false); e != nil {
			t.Fatal(e)
		}
		runChange(t, app, recycleReq(app, "remove", "file", sumBytes(data), ""), "access_denied")
	}
	if e := other.Change("work", "", []string{"read", "delete", "restore"}, false); e != nil {
		t.Fatal(e)
	}
	if e := app.Change("work", "", []string{"read", "delete", "restore"}, false); e != nil {
		t.Fatal(e)
	}
	runChange(t, app, recycleReq(app, "remove", "file", sumBytes(data), ""), "completed")
	runChange(t, other, recycleReq(other, "other", "file", sumBytes(data), "remove"), "access_denied")
	restore := recycleReq(app, "restore", "file", sumBytes(data), "remove")
	r, e := app.ChangeTask(t.Context(), recycleReq(app, "version", "file", sumBytes(data), "remove"), "", "unapproved")
	if e != nil || r.ErrorCode != "access_denied" {
		t.Fatal(r, e)
	}
	if e := app.Change("work", "", nil, true); e != nil {
		t.Fatal(e)
	}
	runChange(t, app, restore, "access_denied")
	if e := app.Change("work", "", []string{"read", "delete", "restore"}, false); e != nil {
		t.Fatal(e)
	}
	runChange(t, app, restore, "access_denied")
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("scope changed")
	}
	info, err := app.InspectTrash(t.Context(), "remove")
	if err != nil || info.Root != "work" || info.Path != "file" || !filepath.IsLocal(info.Copy) || info.SHA256 != sumBytes(data) {
		t.Fatal(info, err)
	}
	if _, err = other.InspectTrash(t.Context(), "remove"); err == nil {
		t.Fatal("wrong session located copy")
	}
	copyPath := filepath.Join(app.State, info.Copy)
	if b, e := os.ReadFile(copyPath); e != nil || !bytes.Equal(b, data) {
		t.Fatal("private backup", e)
	}
	writeSample(t, copyPath, []byte("tampered"))
	if _, err = app.InspectTrash(t.Context(), "remove"); err == nil {
		t.Fatal("accepted modified backup")
	}
}

func TestRecycleInvalid(t *testing.T) {
	a, root := recycleSetup(t)
	file := filepath.Join(root, "file")
	data := []byte("unchanged")
	writeSample(t, file, data)
	for _, bad := range []string{"permanent", "recursive", "content", "restore_id"} {
		runChange(t, a, changeRequest(a, "invalid", "server_delete", map[string]any{"path": "file", "expected_sha256": sumBytes(data), bad: true}), "invalid_request")
	}
	for _, bad := range []string{"../file", ".git/key", ".env", "file:stream", "./file"} {
		runChange(t, a, recycleReq(a, "bad", bad, sumBytes(data), ""), "access_denied")
	}
	if e := os.Link(file, file+".alias"); e != nil {
		t.Fatal(e)
	}
	runChange(t, a, recycleReq(a, "link", "file", sumBytes(data), ""), "access_denied")
	if e := os.Remove(file + ".alias"); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(file+":private", data, 0600); e != nil {
		t.Fatal(e)
	}
	runChange(t, a, recycleReq(a, "stream", "file", sumBytes(data), ""), "access_denied")
	if b, e := os.ReadFile(file); e != nil || !bytes.Equal(data, b) {
		t.Fatal("lost file", e)
	}
}

func TestRecycleJunction(t *testing.T) {
	a, root := recycleSetup(t)
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte("must stay in place")
	writeSample(t, filepath.Join(sub, "old"), data)
	runChange(t, a, recycleReq(a, "first", "sub/old", sumBytes(data), ""), "completed")
	if err := os.Rename(sub, sub+"-old"); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeSample(t, filepath.Join(outside, "file"), data)
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", sub, outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	runChange(t, a, recycleReq(a, "second", "sub/file", sumBytes(data), ""), "access_denied")
	runChange(t, a, recycleReq(a, "restore", "sub/old", sumBytes(data), "first"), "access_denied")
	if _, e := os.Stat(filepath.Join(outside, "old")); !os.IsNotExist(e) {
		t.Fatal("escaped during restore")
	}
	if b, e := os.ReadFile(filepath.Join(outside, "file")); e != nil || !bytes.Equal(b, data) {
		t.Fatal("escaped during delete")
	}
}

func TestRecycleDeleteOnly(t *testing.T) {
	a, root := recycleSetup(t)
	app := Access{a.State, "douyin", "session"}
	if err := app.Change("work", "", []string{"read", "delete"}, false); err != nil {
		t.Fatal(err)
	}
	data := []byte("owned")
	writeSample(t, filepath.Join(root, "file"), data)
	runChange(t, app, recycleReq(app, "first", "file", sumBytes(data), ""), "completed")
	runChange(t, app, recycleReq(app, "restore", "file", sumBytes(data), "first"), "access_denied")
	if _, e := app.InspectTrash(t.Context(), "first"); e != nil {
		t.Fatal(e)
	}
}

func TestRecycleTamper(t *testing.T) {
	for _, kind := range []string{"content", "identity", "parent", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			a, root := recycleSetup(t)
			data := []byte("private")
			if e := os.Mkdir(filepath.Join(root, "sub"), 0700); e != nil {
				t.Fatal(e)
			}
			target := filepath.Join(root, "sub", "file")
			writeSample(t, target, data)
			runChange(t, a, recycleReq(a, "del", "sub/file", sumBytes(data), ""), "completed")
			w, err := a.snapshot()
			if err != nil {
				t.Fatal(err)
			}
			backup := filepath.Join(a.State, "component-tasks", ID, "trash", trashName(w, "approved", changeSpec{RestoreID: "del"}))
			want := "resource_changed"
			switch kind {
			case "parent":
				if e := os.Rename(filepath.Dir(target), filepath.Dir(target)+"-old"); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(filepath.Dir(target), 0700); e != nil {
					t.Fatal(e)
				}
			case "identity":
				if e := os.Rename(backup, backup+".old"); e != nil {
					t.Fatal(e)
				}
				writeSample(t, backup, data)
			case "content":
				writeSample(t, backup, []byte("changed"))
			case "hardlink":
				if e := os.Link(backup, backup+".alias"); e != nil {
					t.Fatal(e)
				}
				want = "access_denied"
			}
			runChange(t, a, recycleReq(a, "restore", "sub/file", sumBytes(data), "del"), want)
			if _, e := os.Stat(target); !os.IsNotExist(e) {
				t.Fatal("restored altered file")
			}
			if _, e := os.Stat(backup); e != nil {
				t.Fatal("lost backup")
			}
		})
	}
}

func TestRecycleInterrupt(t *testing.T) {
	for _, action := range []string{"cancel", "revoke"} {
		t.Run(action, func(t *testing.T) {
			a, root := recycleSetup(t)
			file := filepath.Join(root, "old")
			data := bytes.Repeat([]byte("abc"), 800000)
			writeSample(t, file, data)
			w, e := a.snapshot()
			if e != nil {
				t.Fatal(e)
			}
			req, _, e := normalizeChange(recycleReq(a, "drop", "old", sumBytes(data), ""))
			if e != nil {
				t.Fatal(e)
			}
			svc, e := a.changeService("approved", w, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer svc.Store.Close()
			resolve := svc.Resolve
			interrupted := false
			svc.Resolve = func(req tooltask.Request) (tooltask.Plan, error) {
				plan, e := resolve(req)
				execute := plan.Execute
				plan.Execute = func(ctx context.Context, check func(tooltask.Progress) error) tooltask.Outcome {
					return execute(ctx, func(p tooltask.Progress) error {
						if !interrupted && p.Processed >= int64(len(data)) {
							interrupted = true
							if action == "cancel" {
								runChange(t, a, tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "cancel"}, "in_progress_or_unknown")
							} else if err := a.Change("work", "", nil, true); err != nil {
								t.Fatal(err)
							}
						}
						return check(p)
					})
				}
				return plan, e
			}
			r := svc.Run(t.Context(), req)
			if !interrupted || r.State != "cancelled" && r.ErrorCode != "access_denied" {
				t.Fatal(r)
			}
			if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) {
				t.Fatal("original lost")
			}
			if files, e := os.ReadDir(filepath.Join(a.State, "component-tasks", ID, "trash")); e != nil || len(files) != 0 {
				t.Fatal(files, e)
			}
		})
	}
}

func TestRecycleCrash(t *testing.T) {
	for _, test := range []struct{ kind, point, result string }{
		{"delete", "prepared", "not_deleted"},
		{"delete", "source_removed", "completed"},
		{"restore", "prepared", "not_published"},
		{"restore", "output_published", "completed"},
		{"restore", "trash_consumed", "completed"},
	} {
		t.Run(test.kind+"-"+test.point, func(t *testing.T) {
			a, file, control := crashDuringPublish(t, test.kind, test.point)
			runChange(t, a, control, test.result)
			runChange(t, a, control, test.result)
			if test.kind == "delete" && test.result == "completed" || test.kind == "restore" && test.result == "not_published" {
				if _, err := os.Stat(file); !os.IsNotExist(err) {
					t.Fatal("unexpected file")
				}
				id := "write"
				if test.kind == "restore" {
					id = "drop"
				}
				runChange(t, a, recycleReq(a, "retry", "示例.txt", sumBytes([]byte("original")), id), "completed")
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != "original" {
				t.Fatal("lost original", err)
			}
			if files, e := os.ReadDir(filepath.Join(a.State, "component-tasks", ID, "trash")); e != nil || len(files) != 0 {
				t.Fatal(files, e)
			}
		})
	}
	t.Run("missing-copy", func(t *testing.T) {
		a, file, control := crashDuringPublish(t, "restore", "prepared")
		vault := filepath.Join(a.State, "component-tasks", ID, "trash")
		files, e := os.ReadDir(vault)
		if e != nil || len(files) != 1 {
			t.Fatal(files, e)
		}
		name := filepath.Join(vault, files[0].Name())
		if e = os.Rename(name, name+".away"); e != nil {
			t.Fatal(e)
		}
		runChange(t, a, control, "in_progress_or_unknown")
		stages, e := filepath.Glob(filepath.Join(filepath.Dir(file), stagingPrefix+"*"))
		if e != nil || len(stages) != 1 {
			t.Fatal("lost remaining stage", e)
		}
		if b, e := os.ReadFile(stages[0]); e != nil || string(b) != "original" {
			t.Fatal("changed stage", e)
		}
	})
	t.Run("recreated", func(t *testing.T) {
		a, file, control := crashDuringPublish(t, "delete", "source_removed")
		writeSample(t, file, []byte("original"))
		runChange(t, a, control, "in_progress_or_unknown")
		if b, err := os.ReadFile(file); err != nil || string(b) != "original" {
			t.Fatal("lost external file")
		}
	})
}
