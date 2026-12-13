package projecttask

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
)

func setupTreeCopy(t *testing.T, cross, recursive bool) (Access, string, string) {
	a, src := setupTree(t)
	dst := src
	rights := []string{"list", "read", "recursive"}
	write := []string{"create", "mkdir", "recursive"}
	if cross {
		dst = t.TempDir()
		if e := a.Change("output", dst, write, false); e != nil {
			t.Fatal(e)
		}
	} else {
		rights = append(rights, "create", "mkdir")
	}
	if e := a.Change("work", src, rights, false); e != nil {
		t.Fatal(e)
	}
	if recursive {
		fillTree(t, src)
	}
	return a, src, dst
}
func previewTreeCopy(t *testing.T, a Access, recursive bool) map[string]any {
	t.Helper()
	return query(t, a, "server_copy_preview", map[string]any{"path": "目录", "recursive": recursive}, "completed").Result.(map[string]any)
}
func treeCopyReq(a Access, preview map[string]any, cross bool) tooltask.Request {
	p := map[string]any{"path": "副本"}
	for _, k := range []string{"source", "resource_version", "directory", "expected_sha256"} {
		p[k] = preview[k]
	}
	req := changeRequest(a, "tree-cp", "server_copy", p)
	if cross {
		req.Resources = append(req.Resources, "output")
	}
	return req
}
func TestCopyTreeHappy(t *testing.T) {
	for _, cross := range []bool{false, true} {
		for _, recursive := range []bool{false, true} {
			a, src, dst := setupTreeCopy(t, cross, recursive)
			before := previewTreeCopy(t, a, recursive)
			req := treeCopyReq(a, before, cross)
			r := runChange(t, a, req, "completed")
			if len(r.Manifest) != before["directory"].(treeSpec).Entries || r.Progress.Processed != int64(len(r.Manifest)) || len(r.Artifacts) != 1 || r.Artifacts[0].SHA256 != before["expected_sha256"] {
				t.Fatal(r)
			}
			if r.Manifest[0].Version == before["manifest"].([]tooltask.ManifestEntry)[0].Version {
				t.Fatal("returned source IDs")
			}
			if recursive {
				for _, folder := range []string{filepath.Join(src, "目录"), filepath.Join(dst, "副本")} {
					if st, e := os.Stat(filepath.Join(folder, "嵌套", "空")); e != nil || !st.IsDir() {
						t.Fatal(st, e)
					}
					if b, e := os.ReadFile(filepath.Join(folder, "嵌套", "sample.bin")); e != nil || !bytes.Equal(b, []byte{0, 1, 255, 127}) {
						t.Fatal(b, e)
					}
				}
			}
			writeSample(t, filepath.Join(dst, "副本", "later"), []byte("extra"))
			if !runChange(t, a, req, "completed").Reused {
				t.Fatal("reissued")
			}
			req.TaskID = "duplicate"
			runChange(t, a, req, "already_exists")
			if b, e := os.ReadFile(filepath.Join(dst, "副本", "later")); e != nil || string(b) != "extra" {
				t.Fatal(b, e)
			}
		}
	}
}
func TestCopyTreeScope(t *testing.T) {
	a, src, dst := setupTreeCopy(t, true, true)
	q := map[string]any{"path": "目录", "recursive": true, "limit": 2}
	page := query(t, a, "server_copy_preview", q, "partial")
	req := treeCopyReq(a, page.Result.(map[string]any), true)
	query(t, a, "server_copy_preview", page.Continuation, "partial")
	query(t, a, "server_copy_preview", map[string]any{"path": "目录"}, "directory_not_empty")
	name := filepath.Join(src, "目录", "内容.txt")
	if e := os.Rename(name, filepath.Join(src, "orig")); e != nil {
		t.Fatal(e)
	}
	writeSample(t, name, []byte("测试"))
	query(t, a, "server_copy_preview", page.Continuation, "resource_changed")
	runChange(t, a, req, "resource_changed")
	if b, e := os.ReadDir(dst); e != nil || len(b) != 0 {
		t.Fatal(b, e)
	}
	for _, row := range []struct{ key, ops string }{
		{"work", "list,read"}, {"work", "read,recursive"}, {"work", "list,recursive"},
		{"output", "create,recursive"}, {"output", "mkdir,recursive"}, {"output", "mkdir,create"},
	} {
		a, src, dst = setupTreeCopy(t, true, true)
		req = treeCopyReq(a, previewTreeCopy(t, a, true), true)
		root := src
		if row.key == "output" {
			root = dst
		}
		if e := a.Change(row.key, root, strings.Split(row.ops, ","), false); e != nil {
			t.Fatal(e)
		}
		if row.key == "work" {
			query(t, a, "server_copy_preview", q, "access_denied")
		}
		runChange(t, a, req, "access_denied")
	}
	a, src, _ = setupTreeCopy(t, false, true)
	req = treeCopyReq(a, previewTreeCopy(t, a, true), false)
	req.Parameters = bytes.ReplaceAll(req.Parameters, []byte("副本"), []byte("目录/内嵌"))
	runChange(t, a, req, "invalid_request")
	writeSample(t, filepath.Join(src, "目录", ".env"), []byte("private"))
	query(t, a, "server_copy_preview", q, "directory_blocked")
}

func TestCopyTreeSourceLinks(t *testing.T) {
	for _, kind := range []string{"hard-link", "stream", "junction", "target-junction"} {
		t.Run(kind, func(t *testing.T) {
			a, src, dst := setupTreeCopy(t, true, true)
			q := map[string]any{"path": "目录", "recursive": true}
			pre := previewTreeCopy(t, a, true)
			dir := filepath.Join(src, "目录")
			switch kind {
			case "hard-link":
				if e := os.Link(filepath.Join(dir, "内容.txt"), filepath.Join(src, "alias")); e != nil {
					t.Fatal(e)
				}
			case "stream":
				writeSample(t, filepath.Join(dir, "内容.txt")+":extra", []byte("extra"))
			default:
				if kind == "target-junction" {
					dir = dst
				}
				cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(dir, "link"), a.State)
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				if err := cmd.Run(); err != nil {
					t.Fatal(err)
				}
				if kind == "target-junction" {
					req := treeCopyReq(a, pre, true)
					req.Parameters = bytes.ReplaceAll(req.Parameters, []byte("副本"), []byte("link/escaped"))
					runChange(t, a, req, "access_denied")
					if _, e := os.Stat(filepath.Join(a.State, "escaped")); !os.IsNotExist(e) {
						t.Fatal(e)
					}
					return
				}
			}
			query(t, a, "server_copy_preview", q, "directory_blocked")
			runChange(t, a, treeCopyReq(a, pre, true), "directory_blocked")
			if files, e := os.ReadDir(dst); e != nil || len(files) > 0 {
				t.Fatal(files, e)
			}
		})
	}
}

func TestCopyTreeStop(t *testing.T) {
	for _, mode := range []string{"race", "add", "revoke-source", "revoke-target", "cancel", "tamper", "busy"} {
		t.Run(mode, func(t *testing.T) {
			a, src, dst := setupTreeCopy(t, true, true)
			req := treeCopyReq(a, previewTreeCopy(t, a, true), true)
			req, _, err := normalizeChange(req)
			if err != nil {
				t.Fatal(err)
			}
			w, err := a.snapshot()
			if err != nil {
				t.Fatal(err)
			}
			svc, err := a.changeService("approved", w, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer svc.Store.Close()
			control := tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "cancel"}
			count := 0
			var changed string
			svc.Resolve = func(r tooltask.Request) (tooltask.Plan, error) {
				return a.resolveChange(w, r, nil, "approved", svc.Store, func(point string) {
					if point != "tree_copy_entry" {
						return
					}
					count++
					if count != 4 {
						return
					}
					switch mode {
					case "race":
						writeSample(t, filepath.Join(dst, "副本"), []byte("external"))
					case "add":
						writeSample(t, filepath.Join(src, "目录", "新建"), []byte("new"))
					case "cancel":
						runChange(t, a, control, "in_progress_or_unknown")
					case "busy":
						job, e := svc.Store.ComponentJob(t.Context(), ID, a.Caller, req.TaskID)
						if e != nil {
							t.Fatal(e)
						}
						proof, e := svc.Store.ComponentRecovery(t.Context(), job)
						if e != nil {
							t.Fatal(e)
						}
						bad := json.RawMessage(`{}`)
						if e = svc.Store.AdvanceComponentRecovery(t.Context(), job, bad, bad); !errors.Is(e, pluginhost.ErrRevision) {
							t.Fatal("wrong predecessor accepted", e)
						}
						job.Revision--
						if e = svc.Store.AdvanceComponentRecovery(t.Context(), job, proof, bad); !errors.Is(e, pluginhost.ErrRevision) {
							t.Fatal("stale revision accepted", e)
						}
						control.Action = "recover"
						runChange(t, a, control, "in_progress_or_unknown")
					case "tamper":
						dirs, e := os.ReadDir(dst)
						if e != nil || len(dirs) != 1 {
							t.Fatal(dirs, e)
						}
						changed = filepath.Join(dst, dirs[0].Name(), "内容.txt")
						writeSample(t, changed, []byte("external"))
					default:
						root := "work"
						if mode == "revoke-target" {
							root = "output"
						}
						if e := a.Change(root, "", nil, true); e != nil {
							t.Fatal(e)
						}
					}
				})
			}
			r := svc.Run(t.Context(), req)
			if count < 4 {
				t.Fatal(r)
			}
			entries, e := os.ReadDir(dst)
			if e != nil {
				t.Fatal(e)
			}
			if b, e := os.ReadFile(filepath.Join(src, "目录", "内容.txt")); e != nil || string(b) != "测试" {
				t.Fatal("lost original", e)
			}
			if mode == "busy" {
				if r.State != "completed" {
					t.Fatal(r)
				}
				return
			}
			if len(r.Manifest) != 0 || len(r.Artifacts) != 0 {
				t.Fatal("reported unpublished contents", r)
			}
			switch mode {
			case "race":
				if b, e := os.ReadFile(filepath.Join(dst, "副本")); e != nil || string(b) != "external" || len(entries) != 1 || r.ErrorCode != "already_exists" {
					t.Fatal(b, e, r)
				}
			case "tamper":
				if b, e := os.ReadFile(changed); e != nil || string(b) != "external" || len(entries) != 1 || r.State != "needs_review" {
					t.Fatal(b, e, r)
				}
			default:
				want := map[string]string{"cancel": "cancelled", "add": "resource_changed", "revoke-source": "access_denied", "revoke-target": "access_denied"}
				if len(entries) != 0 || r.ErrorCode != want[mode] {
					t.Fatal(entries, r)
				}
			}
		})
	}
}

func TestCopyTreeCrash(t *testing.T) {
	for _, test := range []struct {
		point, want string
		tamper      bool
	}{
		{"tree_copy_entry", "not_published", false}, {"tree_copy_file", "not_published", false}, {"prepared", "not_published", false}, {"tree_copy_published", "completed", false}, {"prepared", "in_progress_or_unknown", true}, {"tree_copy_published", "in_progress_or_unknown", true},
	} {
		t.Run(test.point+"-"+test.want, func(t *testing.T) {
			a, src, dst := setupTreeCopy(t, true, true)
			req := treeCopyReq(a, previewTreeCopy(t, a, true), true)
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
			runChange(t, a, control, "in_progress_or_unknown")
			writeSample(t, filepath.Join(src, "目录", "内容.txt"), []byte("later"))
			files, e := os.ReadDir(dst)
			if e != nil || len(files) != 1 {
				t.Fatal(files, e)
			}
			file := filepath.Join(dst, files[0].Name(), "内容.txt")
			if test.tamper {
				writeSample(t, file, []byte("external"))
			}
			control.Action = "recover"
			r := runChange(t, a, control, test.want)
			runChange(t, a, control, test.want)
			entries, e := os.ReadDir(dst)
			if e != nil {
				t.Fatal(e)
			}
			if test.tamper {
				if b, e := os.ReadFile(file); e != nil || string(b) != "external" {
					t.Fatal(b, e)
				}
			} else if test.want == "completed" {
				b, e := os.ReadFile(filepath.Join(dst, "副本", "内容.txt"))
				if len(entries) != 1 || e != nil || string(b) != "测试" || len(r.Manifest) != 5 {
					t.Fatal(entries, e, r)
				}
			} else if len(entries) != 0 || len(r.Manifest) != 0 {
				t.Fatal("orphan or invalid receipt", entries, r)
			}
		})
	}
}
