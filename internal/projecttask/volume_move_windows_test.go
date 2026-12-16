package projecttask

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"wechat-bot/internal/tooltask"
)

// Set AHS_TEST_MOVE_ROOT to a writable directory on a second local
// volume. Both sides of each test are newly created temporary folders.
func setupVolumeMove(t *testing.T, dir bool) (Access, tooltask.Request, string, string) {
	t.Helper()
	root := os.Getenv("AHS_TEST_MOVE_ROOT")
	if root == "" {
		t.Skip("set AHS_TEST_MOVE_ROOT for real cross-volume moves")
	}
	a, src := selectWorkspace(t)
	if !filepath.IsAbs(root) || filepath.VolumeName(root) == filepath.VolumeName(src) {
		t.Fatal("expected a second volume")
	}
	dst, e := os.MkdirTemp(root, "ahs-move-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := os.RemoveAll(dst); e != nil {
			t.Error(e)
		}
	})
	if e = a.Change("work", src, []string{"read", "move", "list", "recursive"}, false); e != nil {
		t.Fatal(e)
	}
	if e = a.Change("output", dst, []string{"create", "mkdir", "recursive"}, false); e != nil {
		t.Fatal(e)
	}
	var req tooltask.Request
	name := "目录"
	if dir {
		fillTree(t, src)
		req = treeCopyReq(a, previewTreeCopy(t, a, true), true)
	} else {
		name = "记录.bin"
		writeSample(t, filepath.Join(src, name), bytes.Repeat([]byte{0, 255, 127}, 400001))
		req = copyRequest(t, a, "file", name, "副本", true)
	}
	req.Operation = "server_move"
	return a, req, filepath.Join(src, name), filepath.Join(dst, "副本")
}

func interruptedMove(t *testing.T, a Access, req tooltask.Request, point string) tooltask.Request {
	t.Helper()
	raw, _ := json.Marshal(req)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPublicationProcess$")
	cmd.Env = append(os.Environ(), "AHS_TEST_PUBLISH_CHILD="+a.State, "AHS_TEST_TREE_REQUEST="+string(raw), "AHS_TEST_PUBLISH_STOP="+point)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	log, e := cmd.CombinedOutput()
	var stopped *exec.ExitError
	if !errors.As(e, &stopped) || stopped.ExitCode() != 72 {
		t.Fatalf("unexpected child %v %s", e, log)
	}
	ctrl := tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "status"}
	runChange(t, a, ctrl, "in_progress_or_unknown")
	ctrl.Action = "recover"
	return ctrl
}
func verifyVolumeResult(t *testing.T, from, to string, dir bool, r tooltask.Receipt) {
	t.Helper()
	if r.Move == nil || !r.Move.TargetVerified || r.Move.SourceState != "removed" || r.Move.Remaining != 0 || len(r.Manifest) != int(r.Progress.Total) || r.Progress.Processed != r.Progress.Total || len(r.Artifacts) != 1 {
		t.Fatal(r)
	}
	if _, e := os.Stat(from); !os.IsNotExist(e) {
		t.Fatal("source exists", e)
	}
	if dir {
		if b, e := os.ReadFile(filepath.Join(to, "嵌套", "sample.bin")); e != nil || !bytes.Equal(b, []byte{0, 1, 255, 127}) {
			t.Fatal(b, e)
		}
		if b, e := os.ReadFile(filepath.Join(to, "内容.txt")); e != nil || string(b) != "测试" {
			t.Fatal(b, e)
		}
		if st, e := os.Stat(filepath.Join(to, "嵌套", "空")); e != nil || !st.IsDir() {
			t.Fatal(e)
		}
	} else if b, e := os.ReadFile(to); e != nil || !bytes.Equal(b, bytes.Repeat([]byte{0, 255, 127}, 400001)) {
		t.Fatal(len(b), e)
	}
}

func TestVolumeMoveCrash(t *testing.T) {
	for _, tc := range []struct {
		stop, want string
		dir        bool
		removed    int
	}{
		{"move_staged", "not_published", true, 0},
		{"prepared", "not_published", false, 0},
		{"prepared", "not_published", true, 0},
		{"move_published", "partial", true, 0},
		{"move_verified", "partial", false, 0},
		{"purge_confirmed", "partial", true, 1},
		{"purge_confirmed", "completed", false, 1},
		{"purge_unlinked", "in_progress_or_unknown", true, 0},
		{"purge_unlinked", "in_progress_or_unknown", false, 0},
	} {
		t.Run(tc.stop, func(t *testing.T) {
			a, req, from, to := setupVolumeMove(t, tc.dir)
			ctrl := interruptedMove(t, a, req, tc.stop)
			r := runChange(t, a, ctrl, tc.want)
			runChange(t, a, ctrl, tc.want)
			if r.Progress.Processed != int64(tc.removed) {
				t.Fatal(r.Progress)
			}
			switch tc.want {
			case "not_published":
				if _, e := os.Stat(from); e != nil {
					t.Fatal(e)
				}
				if files, e := os.ReadDir(filepath.Dir(to)); e != nil || len(files) != 0 {
					t.Fatal(files, e)
				}
				req.TaskID = "retry"
				r = runChange(t, a, req, "completed")
			case "partial":
				if r.Move == nil || !r.Move.TargetVerified || r.Move.Remaining != int(r.Progress.Total)-tc.removed || len(r.Continuation) == 0 {
					t.Fatal(r)
				}
				if _, e := os.Stat(from); e != nil {
					t.Fatal(e)
				}
				req.Parameters = r.Continuation
				req.TaskID = "resume"
				if tc.removed > 0 {
					next := interruptedMove(t, a, req, "purge_confirmed")
					p := runChange(t, a, next, "partial")
					if p.Move.Remaining != 3 || p.Progress.Processed != 2 {
						t.Fatal(p)
					}
					req.TaskID = "another"
					req.Parameters = p.Continuation
				}
				r = runChange(t, a, req, "completed")
				if !runChange(t, a, req, "completed").Reused {
					t.Fatal("replayed")
				}
			case "in_progress_or_unknown":
				if _, e := os.Stat(to); e != nil || len(r.Continuation) != 0 {
					t.Fatal(e, r)
				}
				return
			}
			verifyVolumeResult(t, from, to, tc.dir, r)
		})
	}
}

func TestVolumeMoveGuards(t *testing.T) {
	for _, mode := range []string{"redirect", "replace", "source", "wrong-id", "stale-version", "conflict", "extra", "tamper"} {
		t.Run(mode, func(t *testing.T) {
			dir := mode != "stale-version"
			a, req, from, to := setupVolumeMove(t, dir)
			if mode == "conflict" {
				writeSample(t, to, []byte("mine"))
				runChange(t, a, req, "already_exists")
				if b, e := os.ReadFile(to); e != nil || string(b) != "mine" {
					t.Fatal(b, e)
				}
				return
			}
			ctrl := interruptedMove(t, a, req, "move_published")
			if mode == "tamper" {
				writeSample(t, filepath.Join(to, "内容.txt"), []byte("other"))
				runChange(t, a, ctrl, "in_progress_or_unknown")
				return
			}
			r := runChange(t, a, ctrl, "partial")
			if r.Move == nil || r.Move.SourceState != "retained" {
				t.Fatal(r)
			}
			req.TaskID = "more"
			req.Parameters = r.Continuation
			want := "resource_changed"
			switch mode {
			case "redirect":
				req.Parameters = bytes.ReplaceAll(req.Parameters, []byte("副本"), []byte("其他"))
			case "replace":
				path := filepath.Join(to, "内容.txt")
				if e := os.Rename(path, to+".old"); e != nil {
					t.Fatal(e)
				}
				writeSample(t, path, []byte("测试"))
			case "extra":
				writeSample(t, filepath.Join(to, "新建"), []byte("later"))
			case "source":
				writeSample(t, filepath.Join(from, "内容.txt"), []byte("new"))
			case "stale-version":
				if e := os.Rename(from, from+".old"); e != nil {
					t.Fatal(e)
				}
				writeSample(t, from, bytes.Repeat([]byte{0, 255, 127}, 400001))
			case "wrong-id":
				req.Parameters = bytes.ReplaceAll(req.Parameters, []byte("tree-cp"), []byte("bad-task"))
				want = "access_denied"
			}
			runChange(t, a, req, want)
			if _, e := os.Stat(from); e != nil {
				t.Fatal("lost source", e)
			}
			if _, e := os.Stat(to); e != nil {
				t.Fatal("lost target", e)
			}
		})
	}
}

func TestVolumeMoveControl(t *testing.T) {
	for _, mode := range []string{"cancel-before", "cancel", "cancel-partial", "revoke-source", "revoke-target", "locked", "tamper", "conflict", "busy"} {
		t.Run(mode, func(t *testing.T) {
			a, req, from, to := setupVolumeMove(t, true)
			norm, _, e := normalizeChange(req)
			if e != nil {
				t.Fatal(e)
			}
			w, e := a.snapshot()
			if e != nil {
				t.Fatal(e)
			}
			svc, e := a.changeService("approved", w, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer svc.Store.Close()
			point := "move_verified"
			switch mode {
			case "cancel-before", "conflict":
				point = "move_staged"
			case "cancel-partial":
				point = "purge_confirmed"
			case "tamper":
				point = "move_published"
			}
			hit := false
			svc.Resolve = func(q tooltask.Request) (tooltask.Plan, error) {
				return a.resolveChange(w, q, nil, "approved", svc.Store, func(where string) {
					if where != point || hit {
						return
					}
					hit = true
					switch mode {
					case "cancel-before", "cancel", "cancel-partial":
						runChange(t, a, tooltask.Request{Protocol: 1, TaskID: req.TaskID, Caller: a.Caller, Tool: ID, Action: "cancel"}, "in_progress_or_unknown")
					case "revoke-source", "revoke-target":
						root := "work"
						if mode == "revoke-target" {
							root = "output"
						}
						if e := a.Change(root, "", nil, true); e != nil {
							t.Fatal(e)
						}
					case "locked":
						if e := os.WriteFile(filepath.Join(to, "嵌套", "sample.bin"), []byte("overwrite"), 0600); e == nil {
							t.Fatal("destination not locked")
						}
					case "busy":
						runChange(t, a, tooltask.Request{Protocol: 1, TaskID: req.TaskID, Caller: a.Caller, Tool: ID, Action: "recover"}, "in_progress_or_unknown")
					case "tamper":
						writeSample(t, filepath.Join(to, "内容.txt"), []byte("external"))
					case "conflict":
						writeSample(t, to, []byte("external"))
					}
				})
			}
			r := svc.Run(t.Context(), norm)
			if !hit {
				t.Fatal(r)
			}
			switch mode {
			case "locked", "busy":
				verifyVolumeResult(t, from, to, true, r)
				return
			case "cancel-before":
				if r.State != "cancelled" {
					t.Fatal(r)
				}
				if files, e := os.ReadDir(filepath.Dir(to)); e != nil || len(files) != 0 {
					t.Fatal(files, e)
				}
			case "cancel", "cancel-partial":
				if r.State != "cancelled" || r.Move == nil || !r.Move.TargetVerified || len(r.Continuation) == 0 {
					t.Fatal(r)
				}
				if mode == "cancel" && r.Move.SourceState != "retained" || mode == "cancel-partial" && (r.Move.SourceState != "partial" || r.Move.Remaining != 4) {
					t.Fatal(r.Move)
				}
				if _, e := os.Stat(from); e != nil {
					t.Fatal(e)
				}
				req.TaskID = "continue"
				req.Parameters = r.Continuation
				verifyVolumeResult(t, from, to, true, runChange(t, a, req, "completed"))
				return
			case "revoke-source", "revoke-target":
				if r.ErrorCode != "access_denied" {
					t.Fatal(r)
				}
			case "tamper":
				if r.State != "needs_review" {
					t.Fatal(r)
				}
			case "conflict":
				if r.ErrorCode != "already_exists" {
					t.Fatal(r)
				}
				if b, e := os.ReadFile(to); e != nil || string(b) != "external" {
					t.Fatal(b, e)
				}
			}
			if b, e := os.ReadFile(filepath.Join(from, "内容.txt")); e != nil || string(b) != "测试" {
				t.Fatal(b, e)
			}
			if _, e := os.Stat(filepath.Join(from, "嵌套", "空")); e != nil {
				t.Fatal(e)
			}
		})
	}
}
