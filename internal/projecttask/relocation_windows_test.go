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

	"wechat-bot/internal/tooltask"
)

func setupRelocation(t *testing.T, kind string, dir bool) (Access, tooltask.Request, string, string) {
	t.Helper()
	cross := kind == "cross"
	a, src, dst := setupTreeCopy(t, cross, dir)
	rights := []string{"read", "move", "rename", "list", "recursive"}
	if !cross {
		rights = append(rights, "create", "mkdir")
	}
	if e := a.Change("work", src, rights, false); e != nil {
		t.Fatal(e)
	}
	var req tooltask.Request
	from := "原件.bin"
	if dir {
		from = "目录"
		req = treeCopyReq(a, previewTreeCopy(t, a, true), cross)
	} else {
		writeSample(t, filepath.Join(src, from), []byte{0, 255, 65, 0, 12})
		req = copyRequest(t, a, "file", from, "副本", cross)
	}
	req.Operation = "server_move"
	target := "整理"
	if kind == "rename" {
		req.Operation = "server_rename"
	}
	if kind == "local" {
		if e := os.Mkdir(filepath.Join(dst, "收件"), 0700); e != nil {
			t.Fatal(e)
		}
		target = "收件/整理"
	}
	req.Parameters = bytes.ReplaceAll(req.Parameters, []byte("副本"), []byte(target))
	return a, req, filepath.Join(src, from), filepath.Join(dst, filepath.FromSlash(target))
}

func TestRelocation(t *testing.T) {
	for _, kind := range []string{"rename", "local", "cross"} {
		for _, dir := range []bool{false, true} {
			t.Run(kind, func(t *testing.T) {
				a, req, from, to := setupRelocation(t, kind, dir)
				// On Windows os.Stat loads the file ID lazily, after the original name is gone.
				f, e := os.Open(from)
				if e != nil {
					t.Fatal(e)
				}
				before, e := f.Stat()
				f.Close()
				if e != nil {
					t.Fatal(e)
				}
				r := runChange(t, a, req, "completed")
				n := 1
				if dir {
					n = 5
				}
				if len(r.Artifacts) != 1 || len(r.Manifest) != n || r.Progress.Total != int64(n) || r.Progress.Processed != r.Progress.Total {
					t.Fatal(r)
				}
				if _, e = os.Stat(from); !os.IsNotExist(e) {
					t.Fatal("original still present", e)
				}
				if st, e := os.Stat(to); e != nil || !os.SameFile(before, st) {
					t.Fatal("identity", st, e)
				}
				if dir {
					if b, e := os.ReadFile(filepath.Join(to, "嵌套", "sample.bin")); e != nil || !bytes.Equal(b, []byte{0, 1, 255, 127}) {
						t.Fatal(b, e)
					}
					if st, e := os.Stat(filepath.Join(to, "嵌套", "空")); e != nil || !st.IsDir() {
						t.Fatal(e)
					}
				} else if b, e := os.ReadFile(to); e != nil || r.Artifacts[0].SHA256 != sumBytes(b) {
					t.Fatal(e)
				}
				writeSample(t, from, []byte("new"))
				if !runChange(t, a, req, "completed").Reused {
					t.Fatal("repeated")
				}
				if b, e := os.ReadFile(from); e != nil || string(b) != "new" {
					t.Fatal("later file disturbed", e)
				}
				if _, e := a.VerifyChange(t.Context(), req, "", "approved", r); e == nil {
					t.Fatal("accepted occupied source")
				}
			})
		}
	}
}

func TestRelocationCrash(t *testing.T) {
	for _, tc := range []struct {
		kind, stop, change, want string
		dir                      bool
	}{
		{"rename", "prepared", "", "not_moved", false},
		{"rename", "relocated", "", "completed", true},
		{"cross", "prepared", "", "not_moved", true},
		{"cross", "relocated", "", "completed", false},
		{"cross", "relocated", "", "completed", true},
		{"local", "relocated", "tamper", "in_progress_or_unknown", true},
		{"local", "relocated", "parent", "in_progress_or_unknown", false},
		{"rename", "relocated", "both", "in_progress_or_unknown", false},
		{"cross", "prepared", "replaced", "in_progress_or_unknown", false},
	} {
		t.Run(tc.kind+"-"+tc.stop+"-"+tc.change, func(t *testing.T) {
			a, req, from, to := setupRelocation(t, tc.kind, tc.dir)
			raw, _ := json.Marshal(req)
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPublicationProcess$")
			cmd.Env = append(os.Environ(), "AHS_TEST_PUBLISH_CHILD="+a.State, "AHS_TEST_TREE_REQUEST="+string(raw), "AHS_TEST_PUBLISH_STOP="+tc.stop)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			log, e := cmd.CombinedOutput()
			var stopped *exec.ExitError
			if !errors.As(e, &stopped) || stopped.ExitCode() != 72 {
				t.Fatalf("unexpected child %v %s", e, log)
			}
			ctrl := tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "status"}
			runChange(t, a, ctrl, "in_progress_or_unknown")
			switch tc.change {
			case "tamper":
				writeSample(t, filepath.Join(to, "内容.txt"), []byte("external"))
			case "parent":
				parent := filepath.Dir(to)
				if e := os.Rename(parent, parent+".bak"); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(parent, 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.Rename(filepath.Join(parent+".bak", filepath.Base(to)), to); e != nil {
					t.Fatal(e)
				}
			case "both":
				writeSample(t, from, []byte("external"))
			case "replaced":
				if e := os.Rename(from, from+".bak"); e != nil {
					t.Fatal(e)
				}
				writeSample(t, from, []byte{0, 255, 65, 0, 12})
			}
			ctrl.Action = "recover"
			r := runChange(t, a, ctrl, tc.want)
			runChange(t, a, ctrl, tc.want)
			if tc.want == "completed" && (len(r.Manifest) == 0 || len(r.Artifacts) != 1) {
				t.Fatal(r)
			}
			if tc.want != "completed" && len(r.Artifacts) != 0 {
				t.Fatal("unverified", r)
			}
			if tc.stop == "prepared" {
				from, to = to, from
			}
			if _, e := os.Stat(to); e != nil {
				t.Fatal("lost item", e)
			}
			if tc.change != "both" {
				if _, e := os.Stat(from); !os.IsNotExist(e) {
					t.Fatal("replayed", e)
				}
			}
		})
	}
}

func TestRelocationInvalid(t *testing.T) {
	a, req, from, _ := setupRelocation(t, "rename", false)
	for _, path := range []string{"../outside", "原件.bin", "sub/other", ".env", "x\\\\y", "C:/other"} {
		test := req
		test.Parameters = bytes.ReplaceAll(req.Parameters, []byte("整理"), []byte(path))
		r, e := a.ChangeTask(t.Context(), test, "", "approved")
		if e != nil || r.State != "rejected" {
			t.Fatal(path, r, e)
		}
	}
	for _, extra := range []string{`"batch":null`, `"transfer":{}`, `"overwrite":true`} {
		test := req
		test.Parameters = append([]byte("{"+extra+","), req.Parameters[1:]...)
		runChange(t, a, test, "invalid_request")
	}
	req.Operation = "server_move"
	runChange(t, a, req, "invalid_request")
	req.Operation = "server_rename"
	req.Resources = append(req.Resources, "output")
	runChange(t, a, req, "invalid_request")
	if _, e := os.Stat(from); e != nil {
		t.Fatal(e)
	}
	a, req, _, _ = setupRelocation(t, "local", true)
	req.Parameters = bytes.ReplaceAll(req.Parameters, []byte("收件/整理"), []byte("目录/子目录"))
	runChange(t, a, req, "invalid_request")
}

func TestRelocationRights(t *testing.T) {
	for _, tc := range []struct{ kind, root, ops string }{
		{"rename", "work", "read,list,move,create,delete,mkdir,recursive"},
		{"rename", "work", "read,list,rename,mkdir,recursive"},
		{"cross", "work", "read,list,rename,delete,recursive"},
		{"cross", "work", "read,move,recursive"},
		{"cross", "work", "list,move,recursive"},
		{"cross", "work", "list,move,read"},
		{"cross", "output", "create,recursive"},
		{"cross", "output", "mkdir,recursive"},
		{"cross", "output", "mkdir,create"},
	} {
		a, req, from, to := setupRelocation(t, tc.kind, true)
		root := filepath.Dir(from)
		if tc.root == "output" {
			root = filepath.Dir(to)
		}
		if e := a.Change(tc.root, root, strings.Split(tc.ops, ","), false); e != nil {
			t.Fatal(e)
		}
		runChange(t, a, req, "access_denied")
		if _, e := os.Stat(from); e != nil {
			t.Fatal(e)
		}
	}
}

func TestRelocationControl(t *testing.T) {
	for _, mode := range []string{"cancel", "revoke-source", "revoke-target", "race", "stale", "child", "occupied", "hardlink", "junction"} {
		t.Run(mode, func(t *testing.T) {
			dir := mode != "hardlink" && mode != "stale"
			a, req, from, to := setupRelocation(t, "cross", dir)
			switch mode {
			case "stale":
				if e := os.Rename(from, from+".bak"); e != nil {
					t.Fatal(e)
				}
				writeSample(t, from, []byte{0, 255, 65, 0, 12})
				runChange(t, a, req, "resource_changed")
			case "hardlink":
				if e := os.Link(from, from+".other"); e != nil {
					t.Fatal(e)
				}
				runChange(t, a, req, "access_denied")
			case "junction":
				external := t.TempDir()
				junction := filepath.Join(from, "new")
				cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", junction, external)
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				if log, e := cmd.CombinedOutput(); e != nil {
					t.Fatal(e, string(log))
				}
				runChange(t, a, req, "directory_blocked")
			default:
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
				hit := false
				svc.Resolve = func(r tooltask.Request) (tooltask.Plan, error) {
					return a.resolveChange(w, r, nil, "approved", svc.Store, func(point string) {
						if point == "relocated" && mode == "occupied" {
							writeSample(t, from, []byte("later"))
							return
						}
						if point != "relocation_checked" {
							return
						}
						hit = true
						switch mode {
						case "race":
							writeSample(t, to, []byte("later"))
						case "child", "occupied":
							writeSample(t, filepath.Join(from, "内容.txt"), []byte("later"))
						case "cancel":
							runChange(t, a, tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: r.TaskID, Tool: ID, Action: "cancel"}, "in_progress_or_unknown")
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
				r := svc.Run(t.Context(), norm)
				want := map[string]string{"cancel": "cancelled", "revoke-source": "access_denied", "revoke-target": "access_denied", "race": "already_exists", "child": "resource_changed", "occupied": "outcome_unknown"}
				if !hit || r.ErrorCode != want[mode] || len(r.Artifacts) != 0 {
					t.Fatal(mode, r)
				}
			}
			if _, e := os.Stat(from); e != nil {
				t.Fatal("lost source", e)
			}
			if mode == "occupied" {
				if b, e := os.ReadFile(from); e != nil || string(b) != "later" {
					t.Fatal(b, e)
				}
				if b, e := os.ReadFile(filepath.Join(to, "内容.txt")); e != nil || string(b) != "later" {
					t.Fatal(b, e)
				}
			} else if mode == "race" {
				if b, e := os.ReadFile(to); e != nil || string(b) != "later" {
					t.Fatal(b, e)
				}
			} else if _, e := os.Stat(to); !os.IsNotExist(e) {
				t.Fatal("unexpected target", e)
			}
		})
	}
}
