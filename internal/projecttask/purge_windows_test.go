package projecttask

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"wechat-bot/internal/tooltask"
)

func setupPermanent(t *testing.T) (Access, string) {
	t.Helper()
	a, root := setupTree(t)
	if e := a.Change("work", root, []string{"list", "read", "delete", "restore", "recursive", "permanent"}, false); e != nil {
		t.Fatal(e)
	}
	return a, root
}
func previewPermanent(t *testing.T, a Access, name string, file, recursive bool) map[string]any {
	t.Helper()
	return query(t, a, "server_delete_preview", map[string]any{"path": name, "file": file, "permanent": true, "recursive": recursive}, "completed").Result.(map[string]any)
}
func permanentRequest(a Access, id string, preview map[string]any) tooltask.Request {
	p := map[string]any{}
	for _, key := range []string{"path", "expected_sha256", "directory", "permanent", "confirmation"} {
		if v, ok := preview[key]; ok {
			p[key] = v
		}
	}
	return changeRequest(a, id, "server_delete", p)
}
func TestPermanentHappy(t *testing.T) {
	for _, kind := range []string{"empty", "file", "recursive"} {
		t.Run(kind, func(t *testing.T) {
			a, root := setupPermanent(t)
			name := "目录"
			if kind == "file" {
				name = "文件.bin"
				writeSample(t, filepath.Join(root, name), []byte{0, 255, 1, 16})
			}
			if kind == "recursive" {
				fillTree(t, root)
			}
			preview := previewPermanent(t, a, name, kind == "file", kind == "recursive")
			req := permanentRequest(a, "purge", preview)
			result := runChange(t, a, req, "completed")
			want := slices.Clone(preview["manifest"].([]tooltask.ManifestEntry))
			slices.Reverse(want)
			if !slices.Equal(result.Manifest, want) || len(result.Artifacts) != 0 || result.Progress.Processed != int64(len(want)) {
				t.Fatal(result)
			}
			var spec changeSpec
			if tooltask.Decode(result.Effective, &spec) != nil || !spec.Permanent || spec.RestoreID != "" {
				t.Fatal("invalid effective parameters")
			}
			if _, e := os.Stat(filepath.Join(root, name)); !os.IsNotExist(e) {
				t.Fatal("still present")
			}
			if _, e := os.Stat(filepath.Join(a.State, "component-tasks", ID, "trash")); !os.IsNotExist(e) {
				t.Fatal("created vault")
			}
			if _, e := a.InspectTrash(t.Context(), req.TaskID); e == nil {
				t.Fatal("restore offered")
			}
			report, e := a.InspectPermanent(t.Context(), req.TaskID)
			if e != nil || report.State != "completed" || !slices.Equal(report.Confirmed, want) {
				t.Fatal(report, e)
			}
			writeSample(t, filepath.Join(root, name), []byte("replacement"))
			if !runChange(t, a, req, "completed").Reused {
				t.Fatal("not reused")
			}
			for _, action := range []string{"status", "recover", "cancel"} {
				r := runChange(t, a, tooltask.Request{Protocol: 1, TaskID: req.TaskID, Tool: ID, Caller: a.Caller, Action: action}, "completed")
				if !slices.Equal(r.Manifest, want) {
					t.Fatal(r)
				}
			}
			if b, e := os.ReadFile(filepath.Join(root, name)); e != nil || string(b) != "replacement" {
				t.Fatal("replayed effect")
			}
		})
	}
}

func TestPermanentRightsAndConfirmation(t *testing.T) {
	a, root := setupPermanent(t)
	fillTree(t, root)
	app := Access{State: a.State, Caller: "douyin", Session: "demo"}
	for _, rights := range [][]string{{"list", "read", "delete", "recursive"}, {"list", "read", "delete", "permanent"}, {"list", "permanent", "recursive", "read"}, {"list", "permanent", "delete", "recursive"}} {
		if e := app.Change("work", "", rights, false); e != nil {
			t.Fatal(e)
		}
		query(t, app, "server_delete_preview", map[string]any{"path": "目录", "permanent": true, "recursive": true}, "access_denied")
		runChange(t, app, permanentRequest(app, "denied", previewPermanent(t, a, "目录", false, true)), "access_denied")
	}
	if e := app.Change("work", "", []string{"list", "read", "delete", "recursive", "permanent"}, false); e != nil {
		t.Fatal(e)
	}
	other := previewPermanent(t, a, "目录", false, true)
	runChange(t, app, permanentRequest(app, "scope", other), "resource_changed")
	normal := treePreview(t, a, true)
	normal["permanent"] = true
	runChange(t, a, permanentRequest(a, "missing", normal), "invalid_request")
	normal["confirmation"] = normal["expected_sha256"]
	runChange(t, a, permanentRequest(a, "forged", normal), "resource_changed")
	delete(normal, "permanent")
	runChange(t, a, permanentRequest(a, "ambiguous", normal), "invalid_request")
	file := filepath.Join(root, "sample")
	writeSample(t, file, []byte("same"))
	first := previewPermanent(t, a, "sample", true, false)
	if e := os.Rename(file, file+".old"); e != nil {
		t.Fatal(e)
	}
	writeSample(t, file, []byte("same"))
	runChange(t, a, permanentRequest(a, "identity", first), "resource_changed")
	now := previewPermanent(t, a, "sample", true, false)
	writeSample(t, file, []byte("new"))
	runChange(t, a, permanentRequest(a, "content", now), "resource_changed")
	if b, e := os.ReadFile(file); e != nil || string(b) != "new" {
		t.Fatal("changed file lost")
	}
	writeSample(t, filepath.Join(root, "目录", ".env"), []byte("private"))
	runChange(t, a, permanentRequest(a, "private", other), "directory_blocked")
	if _, e := os.Stat(filepath.Join(root, "目录", "内容.txt")); e != nil {
		t.Fatal("mutated blocked tree")
	}
	query(t, a, "server_delete_preview", map[string]any{"path": ".", "recursive": true, "permanent": true}, "access_denied")
}

func TestPermanentPartial(t *testing.T) {
	for _, action := range []string{"cancel", "revoke", "replace", "add"} {
		t.Run(action, func(t *testing.T) {
			a, root := setupPermanent(t)
			dir := filepath.Join(root, "目录")
			writeSample(t, filepath.Join(dir, "a"), []byte("A"))
			writeSample(t, filepath.Join(dir, "b"), []byte("B"))
			w, e := a.snapshot()
			if e != nil {
				t.Fatal(e)
			}
			preview := previewPermanent(t, a, "目录", false, true)
			req, _, e := normalizeChange(permanentRequest(a, "partial", preview))
			if e != nil {
				t.Fatal(e)
			}
			svc, e := a.changeService("approved", w, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer svc.Store.Close()
			triggered := false
			svc.Resolve = func(r tooltask.Request) (tooltask.Plan, error) {
				return a.resolveChange(w, r, nil, "approved", svc.Store, func(point string) {
					if point != "purge_confirmed" || triggered {
						return
					}
					triggered = true
					if _, e := os.Stat(filepath.Join(dir, "b")); !os.IsNotExist(e) {
						t.Fatal("not confirmed")
					}
					switch action {
					case "cancel":
						runChange(t, a, tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "cancel"}, "in_progress_or_unknown")
					case "revoke":
						if e := a.Change("work", "", nil, true); e != nil {
							t.Fatal(e)
						}
					case "replace":
						if e := os.Rename(filepath.Join(dir, "a"), filepath.Join(root, "old")); e != nil {
							t.Fatal(e)
						}
						writeSample(t, filepath.Join(dir, "a"), []byte("A"))
					case "add":
						writeSample(t, filepath.Join(dir, "unplanned"), []byte("new"))
					}
				})
			}
			receipt := svc.Run(t.Context(), req)
			if !triggered {
				t.Fatal(receipt)
			}
			audit, e := a.InspectPermanent(t.Context(), req.TaskID)
			if e != nil || len(audit.Confirmed) < 1 || audit.Confirmed[0].Path != "b" {
				t.Fatal(audit, e)
			}
			if action == "revoke" {
				if receipt.ErrorCode != "access_denied" || audit.State != "needs_review" {
					t.Fatal(receipt, audit)
				}
			} else {
				want := "partial"
				if action == "cancel" {
					want = "cancelled"
				}
				if receipt.State != want || len(receipt.Continuation) == 0 || !slices.Equal(receipt.Manifest, audit.Confirmed) {
					t.Fatal(receipt)
				}
				if _, e := a.VerifyChange(t.Context(), permanentRequest(a, "partial", preview), "", "approved", receipt); e != nil {
					t.Fatal(e)
				}
			}
			if action == "add" {
				if b, e := os.ReadFile(filepath.Join(dir, "unplanned")); e != nil || string(b) != "new" || len(audit.Confirmed) != 2 {
					t.Fatal("lost unplanned child", e, audit)
				}
			} else if b, e := os.ReadFile(filepath.Join(dir, "a")); e != nil || string(b) != "A" || len(audit.Confirmed) != 1 {
				t.Fatal("continued", e, audit)
			}
		})
	}
}

func TestPermanentCrash(t *testing.T) {
	for _, test := range []struct {
		point, want string
		single      bool
		count       int
	}{
		{"prepared", "not_deleted", false, 0}, {"purge_unlinked", "in_progress_or_unknown", true, 0}, {"purge_confirmed", "completed", true, 1}, {"purge_confirmed", "partial", false, 1},
	} {
		t.Run(test.point+"-"+test.want, func(t *testing.T) {
			a, root := setupPermanent(t)
			name := "目录"
			if test.single {
				name = "file"
				writeSample(t, filepath.Join(root, name), []byte("file"))
			} else {
				fillTree(t, root)
			}
			preview := previewPermanent(t, a, name, test.single, !test.single)
			req := permanentRequest(a, "interrupt", preview)
			raw, _ := json.Marshal(req)
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPublicationProcess$")
			cmd.Env = append(os.Environ(), "AHS_TEST_PUBLISH_CHILD="+a.State, "AHS_TEST_TREE_REQUEST="+string(raw), "AHS_TEST_PUBLISH_STOP="+test.point)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			log, err := cmd.CombinedOutput()
			var stopped *exec.ExitError
			if !errors.As(err, &stopped) || stopped.ExitCode() != 72 {
				t.Fatalf("unexpected child %v %s", err, log)
			}
			control := tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "status"}
			before := runChange(t, a, control, "in_progress_or_unknown")
			if len(before.Manifest) != test.count {
				t.Fatal(before)
			}
			control.Action = "recover"
			if test.point == "purge_confirmed" {
				func() {
					unlock, e := a.purgeLock(req.TaskID, false)
					if e != nil {
						t.Fatal(e)
					}
					defer unlock()
					runChange(t, a, control, "in_progress_or_unknown")
				}()
			}
			receipt := runChange(t, a, control, test.want)
			if len(receipt.Manifest) != test.count || receipt.Progress.Processed != int64(test.count) {
				t.Fatal(receipt)
			}
			runChange(t, a, control, test.want)
			if test.want == "partial" {
				if len(receipt.Continuation) == 0 {
					t.Fatal("missing continuation")
				}
				left := previewPermanent(t, a, name, false, true)
				if left["directory"].(treeSpec).Entries != 4 {
					t.Fatal("replayed deletion")
				}
				runChange(t, a, permanentRequest(a, "remaining", left), "completed")
			}
		})
	}
}
