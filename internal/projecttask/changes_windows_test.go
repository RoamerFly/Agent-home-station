package projecttask

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"wechat-bot/internal/tooltask"
)

func changeRequest(a Access, key, op string, p any) tooltask.Request {
	req := request(a, op, p)
	req.TaskID, req.Action = key, "submit"
	return req
}
func runChange(t *testing.T, a Access, req tooltask.Request, want string) tooltask.Receipt {
	t.Helper()
	r, err := a.ChangeTask(t.Context(), req, "", "approved")
	if err != nil || r.State != want && r.ErrorCode != want {
		t.Fatalf("wanted %s got %+v %v params %s", want, r, err, r.Effective)
	}
	if _, err = a.VerifyChange(t.Context(), req, "", "approved", r); err != nil {
		t.Fatalf("verify %s: %v %+v", want, err, r)
	}
	return r
}
func sumBytes(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
func setupChanges(t *testing.T) (Access, string) {
	a, root := selectWorkspace(t)
	if err := a.Change("work", root, []string{"mkdir", "create", "read", "edit", "list"}, false); err != nil {
		t.Fatal(err)
	}
	return a, root
}
func TestChangeCreateEditReplay(t *testing.T) {
	a, root := setupChanges(t)
	mk := changeRequest(a, "dir", "server_mkdir", map[string]any{"path": "中文/目录"})
	runChange(t, a, mk, "not_found")
	mk = changeRequest(a, "parents", "server_mkdir", map[string]any{"path": "中文/目录", "parents": true})
	runChange(t, a, mk, "completed")
	mk.TaskID = "existing"
	runChange(t, a, mk, "already_exists")
	file := "中文/目录/样本.bin"
	target := filepath.Join(root, file)
	data := bytes.Repeat([]byte{0, 255, 2, 127}, 530000)
	create := changeRequest(a, "create", "server_write", map[string]any{"path": file, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(data)})
	done := runChange(t, a, create, "completed")
	if done.Reused || done.Artifacts[0].SHA256 != sumBytes(data) {
		t.Fatal(done)
	}
	meta := query(t, a, "server_read", map[string]any{"path": file, "length": 2, "include_sha256": true}, "completed").Result.(map[string]any)
	if meta["file_sha256"] != sumBytes(data) || meta["page_sha256"] != sumBytes(data[:2]) {
		t.Fatal(meta)
	}
	if !runChange(t, a, create, "completed").Reused {
		t.Fatal("replayed")
	}
	create.TaskID = "collision"
	runChange(t, a, create, "already_exists")
	edit := func(id, hash string) tooltask.Request {
		return changeRequest(a, id, "server_edit", map[string]any{"path": file, "expected_sha256": hash, "offset": 1, "length": 2, "content": "变更"})
	}
	runChange(t, a, edit("stale", strings.Repeat("0", 64)), "resource_changed")
	actual, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatal("conflict destroyed original", err)
	}
	call := edit("edit", sumBytes(data))
	edited := runChange(t, a, call, "completed")
	want := append(append([]byte{0}, []byte("变更")...), data[3:]...)
	actual, err = os.ReadFile(target)
	if err != nil || !bytes.Equal(actual, want) || edited.Artifacts[0].SHA256 != sumBytes(want) {
		t.Fatal("incorrect edit", err)
	}
	if !runChange(t, a, call, "completed").Reused {
		t.Fatal("edited twice")
	}
	runChange(t, a, edit("edit", sumBytes(want)), "task_conflict")
	writeSample(t, target, []byte("later"))
	if _, err = a.VerifyChange(t.Context(), call, "", "approved", edited); err == nil {
		t.Fatal("new reply verified against changed file")
	}
	if !runChange(t, a, call, "completed").Reused {
		t.Fatal("historical reply not reused")
	}
	if content, _ := os.ReadFile(target); string(content) != "later" {
		t.Fatal("retry destroyed later work")
	}
	entries, _ := os.ReadDir(filepath.Dir(target))
	if len(entries) != 1 {
		t.Fatal("staging not cleaned", entries)
	}
}

func TestChangeAccessAndStatus(t *testing.T) {
	a, root := setupChanges(t)
	app := Access{a.State, "wechat", "example"}
	req := changeRequest(app, "task", "server_write", map[string]string{"path": "new.txt", "content": "private-task-content"})
	runChange(t, app, req, "access_denied")
	if err := app.Change("work", "", []string{"create"}, false); err != nil {
		t.Fatal(err)
	}
	done := runChange(t, app, req, "completed")
	query(t, app, "server_read", map[string]string{"path": "new.txt"}, "access_denied")
	runChange(t, app, changeRequest(app, "dir", "server_mkdir", map[string]string{"path": "sub"}), "access_denied")
	runChange(t, app, changeRequest(app, "edit", "server_edit", map[string]string{"path": "new.txt", "expected_sha256": done.Artifacts[0].SHA256, "content": ""}), "access_denied")
	status := tooltask.Request{Protocol: 1, Caller: app.Caller, Tool: ID, TaskID: req.TaskID, Action: "status"}
	runChange(t, app, status, "completed")
	other := Access{a.State, "wechat", "other"}
	runChange(t, other, status, "task_not_found")
	for _, act := range []string{"status", "cancel"} {
		status.Action = act
		r, err := app.ChangeTask(t.Context(), status, "", "other-program")
		if err != nil || r.ErrorCode != "resource_changed" {
			t.Fatal("program changed", r, err)
		}
	}
	if err := app.Change("work", "", nil, true); err != nil {
		t.Fatal(err)
	}
	runChange(t, app, status, "access_denied")
	runChange(t, app, req, "access_denied")
	for _, name := range []string{"../outside.txt", "./file", ".env", ".git/config", "sub\\file", "data:stream", stagingPrefix + "temp", "NUL", "folder./file", filepath.Join(root, "name")} {
		runChange(t, a, changeRequest(a, "invalid", "server_write", map[string]string{"path": name, "content": "denied"}), "access_denied")
	}
	for _, p := range []map[string]any{{"path": "new.txt"}, {"path": "new.txt", "content": "x", "overwrite": true}, {"path": "new.txt", "content": "?", "encoding": "base64"}} {
		runChange(t, a, changeRequest(a, "invalid", "server_write", p), "invalid_request")
	}
	if err := os.Link(filepath.Join(root, "new.txt"), filepath.Join(root, "second.txt")); err != nil {
		t.Fatal(err)
	}
	runChange(t, a, changeRequest(a, "link", "server_edit", map[string]string{"path": "new.txt", "expected_sha256": done.Artifacts[0].SHA256, "content": ""}), "access_denied")
	if err := filepath.Walk(a.State, func(name string, info os.FileInfo, e error) error {
		if e != nil {
			return e
		}
		if info.Mode().IsRegular() {
			raw, e := os.ReadFile(name)
			if e != nil {
				return e
			}
			if bytes.Contains(raw, []byte("private-task-content")) {
				t.Fatal("content persisted")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestChangeEditPreservesSpecialFiles(t *testing.T) {
	a, root := setupChanges(t)
	file := filepath.Join(root, "s.txt")
	writeSample(t, file, []byte("source"))
	writeSample(t, file+":extra", []byte("metadata"))
	req := changeRequest(a, "data", "server_edit", map[string]string{"path": "s.txt", "expected_sha256": sumBytes([]byte("source")), "content": "edit"})
	runChange(t, a, req, "access_denied")
	if data, err := os.ReadFile(file + ":extra"); err != nil || string(data) != "metadata" {
		t.Fatal("lost alternate stream", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "source" {
		t.Fatal("changed source", err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(root, "mount"), a.State)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	runChange(t, a, changeRequest(a, "escape", "server_write", map[string]string{"path": "mount/external", "content": "bad"}), "access_denied")
	runChange(t, a, changeRequest(a, "escape-dir", "server_mkdir", map[string]any{"path": "mount/sub", "parents": true}), "access_denied")
	for _, v := range []string{"external", "sub"} {
		if _, err := os.Stat(filepath.Join(a.State, v)); !os.IsNotExist(err) {
			t.Fatal("escaped via junction")
		}
	}
}

func TestChangeCancelledRevokedOrRaced(t *testing.T) {
	for _, action := range []string{"cancel", "revoke", "race"} {
		t.Run(action, func(t *testing.T) {
			a, root := setupChanges(t)
			w, err := a.snapshot()
			if err != nil {
				t.Fatal(err)
			}
			svc, err := a.changeService("approved", w, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer svc.Store.Close()
			req := changeRequest(a, "first", "server_write", map[string]string{"path": "a.txt", "content": "requested"})
			req, data, err := normalizeChange(req)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(root, "a.txt")
			svc.Resolve = func(r tooltask.Request) (tooltask.Plan, error) {
				plan, e := a.resolveChange(w, r, data, "approved", svc.Store, nil)
				execute := plan.Execute
				plan.Execute = func(ctx context.Context, checkpoint func(tooltask.Progress) error) tooltask.Outcome {
					return execute(ctx, func(p tooltask.Progress) error {
						if p.Processed == p.Total {
							switch action {
							case "cancel":
								return tooltask.ErrCancelled
							case "revoke":
								if e := a.Change("work", "", nil, true); e != nil {
									t.Fatal(e)
								}
							case "race":
								writeSample(t, file, []byte("external"))
							}
						}
						return checkpoint(p)
					})
				}
				return plan, e
			}
			got := svc.Run(t.Context(), req)
			if action == "race" {
				actual, e := os.ReadFile(file)
				if got.ErrorCode != "already_exists" || e != nil || string(actual) != "external" {
					t.Fatal(got, e)
				}
			} else if _, e := os.Stat(file); !os.IsNotExist(e) || got.ErrorCode == "" {
				t.Fatal("unexpected publication", got, e)
			}
		})
	}
}

// A second service opens the same private ledger while the first is partway
// through staging. No process restart or signal simulation is needed.
func TestChangeControlFromSecondStore(t *testing.T) {
	a, root := setupChanges(t)
	original := bytes.Repeat([]byte{1, 2, 3}, 800000)
	name := filepath.Join(root, "target")
	writeSample(t, name, original)
	r := changeRequest(a, "stream", "server_edit", map[string]string{"path": "target", "expected_sha256": sumBytes(original), "content": "replaced"})
	req, data, err := normalizeChange(r)
	if err != nil {
		t.Fatal(err)
	}
	w, err := a.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	service, err := a.changeService("approved", w, data)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Store.Close()
	resolve := service.Resolve
	cancelled := false
	service.Resolve = func(req tooltask.Request) (tooltask.Plan, error) {
		plan, e := resolve(req)
		execute := plan.Execute
		plan.Execute = func(ctx context.Context, checkpoint func(tooltask.Progress) error) tooltask.Outcome {
			return execute(ctx, func(p tooltask.Progress) error {
				if !cancelled && p.Processed > 0 && p.Processed < p.Total {
					cancelled = true
					cancel := tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "cancel"}
					receipt := runChange(t, a, cancel, "in_progress_or_unknown")
					if !receipt.CancelRequested {
						t.Fatal(receipt)
					}
				}
				return checkpoint(p)
			})
		}
		return plan, e
	}
	result := service.Run(t.Context(), req)
	if !cancelled || result.State != "cancelled" || len(result.Artifacts) != 0 {
		t.Fatal(result)
	}
	if !runChange(t, a, r, "cancelled").Reused {
		t.Fatal("cancelled job replayed")
	}
	if got, e := os.ReadFile(name); e != nil || !bytes.Equal(got, original) {
		t.Fatal("original changed", e)
	}
	if files, e := os.ReadDir(root); e != nil || len(files) != 1 {
		t.Fatal("stage remains", e)
	}
}
