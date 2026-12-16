package projecttask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"wechat-bot/internal/tooltask"
)

func setupTree(t *testing.T) (Access, string) {
	t.Helper()
	a, root := selectWorkspace(t)
	if e := a.Change("work", root, []string{"list", "read", "delete", "restore", "recursive"}, false); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(root, "目录"), 0700); e != nil {
		t.Fatal(e)
	}
	return a, root
}
func fillTree(t *testing.T, root string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Join(root, "目录", "嵌套", "空"), 0700); e != nil {
		t.Fatal(e)
	}
	writeSample(t, filepath.Join(root, "目录", "嵌套", "sample.bin"), []byte{0, 1, 255, 127})
	writeSample(t, filepath.Join(root, "目录", "内容.txt"), []byte("测试"))
}

func treeRequest(a Access, id, restore string, preview map[string]any) tooltask.Request {
	op := "server_delete"
	params := map[string]any{"path": preview["path"], "directory": preview["directory"], "expected_sha256": preview["expected_sha256"]}
	if restore != "" {
		op = "server_restore"
		params["restore_id"] = restore
	}
	return changeRequest(a, id, op, params)
}
func treePreview(t *testing.T, a Access, recursive bool) map[string]any {
	t.Helper()
	return query(t, a, "server_delete_preview", map[string]any{"path": "目录", "recursive": recursive}, "completed").Result.(map[string]any)
}

func TestTreeRoundTrip(t *testing.T) {
	for _, recursive := range []bool{false, true} {
		a, root := setupTree(t)
		if recursive {
			fillTree(t, root)
		}
		preview := treePreview(t, a, recursive)
		remove := treeRequest(a, "remove", "", preview)
		r := runChange(t, a, remove, "completed")
		if len(r.Manifest) != preview["directory"].(treeSpec).Entries || sumJSON(r.Manifest) != sumJSON(preview["manifest"]) {
			t.Fatal("manifest", r)
		}
		if _, e := os.Stat(filepath.Join(root, "目录")); !os.IsNotExist(e) {
			t.Fatal("not removed", e)
		}
		info, e := a.InspectTrash(t.Context(), "remove")
		if e != nil || !info.Directory || info.SHA256 != preview["expected_sha256"] {
			t.Fatal(info, e)
		}
		if e = os.Mkdir(filepath.Join(root, "目录"), 0700); e != nil {
			t.Fatal(e)
		}
		if !runChange(t, a, remove, "completed").Reused {
			t.Fatal("not reused")
		}
		runChange(t, a, treeRequest(a, "occupied", "remove", preview), "already_exists")
		if e = os.Rename(filepath.Join(root, "目录"), filepath.Join(root, "unrelated")); e != nil {
			t.Fatal(e)
		}
		restored := runChange(t, a, treeRequest(a, "restore", "remove", preview), "completed")
		if sumJSON(restored.Manifest) != sumJSON(r.Manifest) || sumJSON(treePreview(t, a, recursive)) != sumJSON(preview) {
			t.Fatal("changed after restore")
		}
		if _, e = a.InspectTrash(t.Context(), "remove"); e == nil {
			t.Fatal("still in vault")
		}
	}
}

func TestTreePreviewAndRevision(t *testing.T) {
	a, root := setupTree(t)
	fillTree(t, root)
	q := map[string]any{"path": "目录", "limit": 2}
	query(t, a, "server_delete_preview", q, "directory_not_empty")
	q["recursive"] = true
	page := query(t, a, "server_delete_preview", q, "partial")
	second := query(t, a, "server_delete_preview", page.Continuation, "partial")
	last := query(t, a, "server_delete_preview", second.Continuation, "completed")
	before := treePreview(t, a, true)
	var all []tooltask.ManifestEntry
	for _, p := range []QueryReply{page, second, last} {
		v := p.Result.(map[string]any)
		if v["expected_sha256"] != before["expected_sha256"] {
			t.Fatal("mixed pages")
		}
		all = append(all, v["manifest"].([]tooltask.ManifestEntry)...)
	}
	if len(all) != 5 || sumJSON(all) != sumJSON(before["manifest"]) || before["bytes"] != int64(10) {
		t.Fatal(all)
	}
	file := filepath.Join(root, "目录", "内容.txt")
	writeSample(t, file, []byte("变化"))
	query(t, a, "server_delete_preview", page.Continuation, "resource_changed")
	runChange(t, a, treeRequest(a, "old", "", before), "resource_changed")
	if b, e := os.ReadFile(file); e != nil || string(b) != "变化" {
		t.Fatal("lost newer file")
	}
	before = treePreview(t, a, true)
	if e := os.Rename(file, filepath.Join(root, "old")); e != nil {
		t.Fatal(e)
	}
	writeSample(t, file, []byte("变化"))
	runChange(t, a, treeRequest(a, "same-bytes", "", before), "resource_changed")
	before = treePreview(t, a, true)
	writeSample(t, filepath.Join(root, "目录", "new"), nil)
	runChange(t, a, treeRequest(a, "new-child", "", before), "resource_changed")
	if _, e := os.Stat(file); e != nil {
		t.Fatal(e)
	}
}

func TestTreeLargePage(t *testing.T) {
	a, root := setupTree(t)
	for i := 0; i < 305; i++ {
		writeSample(t, filepath.Join(root, "目录", fmt.Sprintf("文件-%03d", i)), []byte{byte(i)})
	}
	q := map[string]any{"path": "目录", "recursive": true, "limit": 253}
	first := query(t, a, "server_delete_preview", q, "partial")
	second := query(t, a, "server_delete_preview", first.Continuation, "completed")
	p := first.Result.(map[string]any)
	left, right := p["manifest"].([]tooltask.ManifestEntry), second.Result.(map[string]any)["manifest"].([]tooltask.ManifestEntry)
	if len(left) != 253 || len(right) != 53 {
		t.Fatal(len(left), len(right))
	}
	removed := runChange(t, a, treeRequest(a, "drop", "", p), "completed")
	restored := runChange(t, a, treeRequest(a, "back", "drop", p), "completed")
	if sumJSON(append(left, right...)) != sumJSON(removed.Manifest) || sumJSON(removed.Manifest) != sumJSON(restored.Manifest) {
		t.Fatal("omitted manifest entries")
	}
}

func TestTreeBackupTamper(t *testing.T) {
	a, root := setupTree(t)
	fillTree(t, root)
	preview := treePreview(t, a, true)
	drop := treeRequest(a, "drop", "", preview)
	removed := runChange(t, a, drop, "completed")
	info, e := a.InspectTrash(t.Context(), "drop")
	if e != nil {
		t.Fatal(e)
	}
	writeSample(t, filepath.Join(a.State, info.Copy, "内容.txt"), []byte("改变"))
	if _, e = a.InspectTrash(t.Context(), "drop"); e == nil {
		t.Fatal("owner inspection missed altered backup")
	}
	if _, e = a.VerifyChange(t.Context(), drop, "", "approved", removed); e == nil {
		t.Fatal("workbench accepted altered directory")
	}
	runChange(t, a, treeRequest(a, "back", "drop", preview), "resource_changed")
	if _, e = os.Stat(filepath.Join(root, "目录")); !os.IsNotExist(e) {
		t.Fatal("restored changed directory")
	}
	if _, e = os.Stat(filepath.Join(a.State, info.Copy)); e != nil {
		t.Fatal("lost altered directory")
	}
}

func TestTreeScope(t *testing.T) {
	a, root := setupTree(t)
	fillTree(t, root)
	app := Access{a.State, "wechat", "room"}
	for _, rights := range [][]string{{"list", "read", "delete", "restore"}, {"read", "delete", "recursive"}, {"list", "delete", "recursive"}, {"list", "read", "recursive"}} {
		if e := app.Change("work", "", rights, false); e != nil {
			t.Fatal(e)
		}
		query(t, app, "server_delete_preview", map[string]any{"path": "目录", "recursive": true}, "access_denied")
		runChange(t, app, treeRequest(app, "drop", "", treePreview(t, a, true)), "access_denied")
	}
	if e := app.Change("work", "", []string{"list", "read", "delete", "restore", "recursive"}, false); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{".", "..", "../目录", "目录/..", ".git", "目录/./嵌套", "目录\\嵌套"} {
		query(t, app, "server_delete_preview", map[string]any{"path": p, "recursive": true}, "access_denied")
	}
	runChange(t, app, treeRequest(app, "scope", "", treePreview(t, a, true)), "resource_changed")
	preview := treePreview(t, app, true)
	runChange(t, app, treeRequest(app, "drop", "", preview), "completed")
	runChange(t, a, treeRequest(a, "other", "drop", preview), "access_denied")
	if e := app.Change("work", "", nil, true); e != nil {
		t.Fatal(e)
	}
	runChange(t, app, treeRequest(app, "restore", "drop", preview), "access_denied")
	if info, e := app.InspectTrash(t.Context(), "drop"); e != nil || !info.Directory {
		t.Fatal(info, e)
	}
}

func TestTreeUnsafeEntries(t *testing.T) {
	for _, kind := range []string{"private", "junction", "hardlink", "stream", "directory-stream"} {
		t.Run(kind, func(t *testing.T) {
			a, root := setupTree(t)
			fillTree(t, root)
			before := treePreview(t, a, true)
			dir := filepath.Join(root, "目录")
			outside := filepath.Join(root, "outside")
			writeSample(t, outside, []byte("preserve"))
			switch kind {
			case "private":
				writeSample(t, filepath.Join(dir, "嵌套", ".env"), []byte("private"))
			case "junction":
				cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(dir, "external"), a.State)
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				if e := cmd.Run(); e != nil {
					t.Fatal(e)
				}
			case "hardlink":
				if e := os.Link(outside, filepath.Join(dir, "link")); e != nil {
					t.Fatal(e)
				}
			case "stream":
				writeSample(t, filepath.Join(dir, "内容.txt")+":stream", []byte("private"))
			case "directory-stream":
				writeSample(t, dir+":stream", []byte("private"))
			}
			query(t, a, "server_delete_preview", map[string]any{"path": "目录", "recursive": true}, "directory_blocked")
			runChange(t, a, treeRequest(a, "unsafe", "", before), "directory_blocked")
			if _, e := os.Stat(dir); e != nil {
				t.Fatal("moved blocked directory")
			}
		})
	}
}

func TestTreeDuringChange(t *testing.T) {
	for _, action := range []string{"cancel", "revoke", "changed", "conflict"} {
		t.Run(action, func(t *testing.T) {
			a, root := setupTree(t)
			fillTree(t, root)
			w, err := a.snapshot()
			if err != nil {
				t.Fatal(err)
			}
			req, _, err := normalizeChange(treeRequest(a, "change", "", treePreview(t, a, true)))
			if err != nil {
				t.Fatal(err)
			}
			svc, err := a.changeService("approved", w, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer svc.Store.Close()
			touched := false
			dir := filepath.Join(root, "目录")
			svc.Resolve = func(r tooltask.Request) (tooltask.Plan, error) {
				plan, e := a.resolveChange(w, r, nil, "approved", svc.Store, func(point string) {
					if point == "prepared" && (action == "changed" || action == "conflict") {
						touched = true
						writeSample(t, filepath.Join(dir, "added"), []byte("late"))
					}
					if point == "tree_moved" && action == "conflict" {
						if e := os.Mkdir(dir, 0700); e != nil {
							t.Fatal(e)
						}
						writeSample(t, filepath.Join(dir, "added"), []byte("replacement"))
					}
				})
				execute := plan.Execute
				plan.Execute = func(ctx context.Context, check func(tooltask.Progress) error) tooltask.Outcome {
					return execute(ctx, func(p tooltask.Progress) error {
						if !touched && p.Processed >= 1 && (action == "cancel" || action == "revoke") {
							touched = true
							if action == "cancel" {
								runChange(t, a, tooltask.Request{Protocol: 1, TaskID: r.TaskID, Caller: a.Caller, Tool: ID, Action: "cancel"}, "in_progress_or_unknown")
							} else if e := a.Change("work", "", nil, true); e != nil {
								t.Fatal(e)
							}
						}
						return check(p)
					})
				}
				return plan, e
			}
			r := svc.Run(t.Context(), req)
			if !touched {
				t.Fatal("not exercised", r)
			}
			want := map[string]string{"cancel": "cancelled", "revoke": "access_denied", "changed": "resource_changed", "conflict": "outcome_unknown"}[action]
			if r.ErrorCode != want {
				t.Fatal(r)
			}
			if action == "conflict" {
				if b, e := os.ReadFile(filepath.Join(dir, "added")); e != nil || string(b) != "replacement" {
					t.Fatal("overwrote replacement")
				}
				files, e := filepath.Glob(filepath.Join(a.State, "component-tasks", ID, "trash", "*", "added"))
				if e != nil || len(files) != 1 {
					t.Fatal(files, e)
				}
				if b, e := os.ReadFile(files[0]); e != nil || string(b) != "late" {
					t.Fatal("lost added file")
				}
			} else if _, e := os.Stat(filepath.Join(dir, "内容.txt")); e != nil {
				t.Fatal(e)
			}
			if action == "changed" {
				if b, e := os.ReadFile(filepath.Join(dir, "added")); e != nil || string(b) != "late" {
					t.Fatal("rollback lost late change")
				}
			}
		})
	}
}

func TestTreeCrash(t *testing.T) {
	for _, restore := range []string{"", "drop"} {
		for _, point := range []string{"prepared", "tree_moved"} {
			t.Run(restore+"-"+point, func(t *testing.T) {
				a, root := setupTree(t)
				fillTree(t, root)
				preview := treePreview(t, a, true)
				if restore != "" {
					runChange(t, a, treeRequest(a, "drop", "", preview), "completed")
				}
				req := treeRequest(a, "interrupt", restore, preview)
				payload, _ := json.Marshal(req)
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPublicationProcess$")
				cmd.Env = append(os.Environ(), "AHS_TEST_PUBLISH_CHILD="+a.State, "AHS_TEST_TREE_REQUEST="+string(payload), "AHS_TEST_PUBLISH_STOP="+point)
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				log, err := cmd.CombinedOutput()
				var stopped *exec.ExitError
				if !errors.As(err, &stopped) || stopped.ExitCode() != 72 {
					t.Fatalf("unexpected child %v %s", err, log)
				}
				control := tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "status"}
				runChange(t, a, control, "in_progress_or_unknown")
				control.Action = "recover"
				want := "completed"
				if point == "prepared" {
					want = "not_deleted"
					if restore != "" {
						want = "not_published"
					}
				}
				r := runChange(t, a, control, want)
				runChange(t, a, control, want)
				if want == "completed" && sumJSON(r.Manifest) != sumJSON(preview["manifest"]) {
					t.Fatal("wrong manifest")
				}
				if restore == "" && point == "tree_moved" || restore != "" && point == "prepared" {
					id := "interrupt"
					if restore != "" {
						id = "drop"
					}
					runChange(t, a, treeRequest(a, "finish", id, preview), "completed")
				}
				if sumJSON(treePreview(t, a, true)) != sumJSON(preview) {
					t.Fatal("lost tree")
				}
			})
		}
	}
}
