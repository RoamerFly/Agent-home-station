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

func copyRequest(t *testing.T, a Access, id, source, path string, cross bool) tooltask.Request {
	t.Helper()
	read := query(t, a, "server_read", map[string]any{"path": source, "length": 0, "include_sha256": true}, "completed").Result.(map[string]any)
	req := changeRequest(a, id, "server_copy", map[string]any{"source": source, "path": path, "expected_sha256": read["file_sha256"], "resource_version": read["resource_version"]})
	if cross {
		req.Resources = append(req.Resources, "output")
	}
	return req
}
func setupCopy(t *testing.T) (Access, string, string) {
	t.Helper()
	a, src := selectWorkspace(t)
	dst := t.TempDir()
	if err := a.Change("work", src, []string{"read"}, false); err != nil {
		t.Fatal(err)
	}
	if err := a.Change("output", dst, []string{"create"}, false); err != nil {
		t.Fatal(err)
	}
	return a, src, dst
}
func TestCopyFile(t *testing.T) {
	a, src, dst := setupCopy(t)
	data := bytes.Repeat([]byte{0, 255, 13, 10, 22}, 450001)
	source := filepath.Join(src, "中文.bin")
	writeSample(t, source, data)
	req := copyRequest(t, a, "cross", "中文.bin", "副本.bin", true)
	r := runChange(t, a, req, "completed")
	if r.Progress.Processed != int64(len(data)) || r.Progress.Processed != r.Progress.Total || len(r.Artifacts) != 1 || r.Artifacts[0].SHA256 != sumBytes(data) {
		t.Fatal(r)
	}
	target := filepath.Join(dst, "副本.bin")
	for _, p := range []string{source, target} {
		if contents, e := os.ReadFile(p); e != nil || !bytes.Equal(data, contents) {
			t.Fatal(p, e)
		}
	}
	writeSample(t, target, []byte("external"))
	if !runChange(t, a, req, "completed").Reused {
		t.Fatal("replayed")
	}
	req.TaskID = "another"
	runChange(t, a, req, "already_exists")
	if b, _ := os.ReadFile(target); string(b) != "external" {
		t.Fatal("overwrote")
	}
	req.Resources = []string{"output", "work"}
	runChange(t, a, req, "access_denied")
	req.Resources = []string{"work"}
	runChange(t, a, req, "access_denied")
	a, src = setupChanges(t)
	writeSample(t, filepath.Join(src, "empty"), nil)
	if e := os.Mkdir(filepath.Join(src, "子目录"), 0700); e != nil {
		t.Fatal(e)
	}
	for i, dest := range []string{"local", "子目录/空文件"} {
		rc := runChange(t, a, copyRequest(t, a, []string{"local", "sub"}[i], "empty", dest, false), "completed")
		if rc.Artifacts[0].Bytes != 0 || rc.Artifacts[0].SHA256 != sumBytes(nil) {
			t.Fatal(rc)
		}
	}
	runChange(t, a, copyRequest(t, a, "same", "empty", "empty", false), "already_exists")
}
func TestCopyPreconditions(t *testing.T) {
	a, src, dst := setupCopy(t)
	file := filepath.Join(src, "a")
	writeSample(t, file, []byte("sample"))
	req := copyRequest(t, a, "original", "a", "b", true)
	for _, row := range []struct{ key, value, want string }{
		{"expected_sha256", strings.Repeat("0", 64), "resource_changed"}, {"resource_version", strings.Repeat("0", 64), "resource_changed"},
		{"expected_sha256", "", "invalid_request"}, {"resource_version", "", "invalid_request"}, {"source", "../outside", "access_denied"}, {"path", "../outside", "access_denied"}, {"source", ".env", "access_denied"}, {"path", ".ssh/key", "access_denied"}, {"source", "a:stream", "access_denied"}, {"overwrite", "true", "invalid_request"},
	} {
		var p map[string]string
		if err := json.Unmarshal(req.Parameters, &p); err != nil {
			t.Fatal(err)
		}
		if row.value != "" {
			p[row.key] = row.value
		} else {
			delete(p, row.key)
		}
		test := changeRequest(a, "bad-"+sumJSON(row.value)[:10]+row.key, "server_copy", p)
		test.Resources = req.Resources
		runChange(t, a, test, row.want)
	}
	if e := os.Rename(file, file+".bak"); e != nil {
		t.Fatal(e)
	}
	writeSample(t, file, []byte("sample"))
	runChange(t, a, req, "resource_changed")
	writeSample(t, file+":hidden", []byte("private"))
	runChange(t, a, copyRequest(t, a, "streams", "a", "b", true), "access_denied")
	if files, e := os.ReadDir(dst); e != nil || len(files) != 0 {
		t.Fatal(files, e)
	}
}

func TestCopyStop(t *testing.T) {
	for _, action := range []string{"revoke-source", "revoke-target", "cancel", "race"} {
		t.Run(action, func(t *testing.T) {
			a, src, dst := setupCopy(t)
			data := bytes.Repeat([]byte("payload"), 330000)
			writeSample(t, filepath.Join(src, "in"), data)
			original := copyRequest(t, a, "stop", "in", "out", true)
			req, _, e := normalizeChange(original)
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
			control := tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "cancel"}
			triggered := false
			svc.Resolve = func(r tooltask.Request) (tooltask.Plan, error) {
				return a.resolveChange(w, r, nil, "approved", svc.Store, func(point string) {
					if point != "copy_chunk" || triggered {
						return
					}
					triggered = true
					switch action {
					case "race":
						writeSample(t, filepath.Join(dst, "out"), []byte("external"))
					case "cancel":
						if !runChange(t, a, control, "in_progress_or_unknown").CancelRequested {
							t.Fatal("cancel ignored")
						}
					default:
						root := "work"
						if action == "revoke-target" {
							root = "output"
						}
						if err := a.Change(root, "", nil, true); err != nil {
							t.Fatal(err)
						}
					}
				})
			}
			r := svc.Run(t.Context(), req)
			if !triggered || len(r.Artifacts) > 0 {
				t.Fatal(r)
			}
			entries, e := os.ReadDir(dst)
			if e != nil {
				t.Fatal(e)
			}
			if action == "race" {
				if b, err := os.ReadFile(filepath.Join(dst, "out")); len(entries) != 1 || err != nil || string(b) != "external" || r.ErrorCode != "already_exists" {
					t.Fatal(entries, err, r)
				}
			} else if len(entries) != 0 || action == "cancel" && r.State != "cancelled" || action != "cancel" && r.ErrorCode != "access_denied" {
				t.Fatal(entries, r)
			}
			if b, err := os.ReadFile(filepath.Join(src, "in")); err != nil || !bytes.Equal(b, data) {
				t.Fatal("source changed", err)
			}
		})
	}
}

func TestCopyCrash(t *testing.T) {
	for _, test := range []struct{ point, want string }{
		{"copy_chunk", "in_progress_or_unknown"}, {"prepared", "not_published"}, {"output_published", "completed"},
	} {
		t.Run(test.point, func(t *testing.T) {
			a, src, dst := setupCopy(t)
			data := bytes.Repeat([]byte("payload"), 330000)
			writeSample(t, filepath.Join(src, "in"), data)
			req := copyRequest(t, a, "interrupt", "in", "out", true)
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
			writeSample(t, filepath.Join(src, "in"), []byte("changed after stop"))
			control.Action = "recover"
			runChange(t, a, control, test.want)
			runChange(t, a, control, test.want)
			entries, e := os.ReadDir(dst)
			if e != nil {
				t.Fatal(e)
			}
			if test.want == "completed" {
				b, e := os.ReadFile(filepath.Join(dst, "out"))
				if len(entries) != 1 || e != nil || !bytes.Equal(b, data) {
					t.Fatal(entries, e)
				}
			} else if len(entries) != 0 {
				t.Fatal("orphan", entries)
			}
		})
	}
}

func TestCopyLinksAndResourceBinding(t *testing.T) {
	a, src := setupChanges(t)
	dst := t.TempDir()
	if err := a.Change("output", dst, []string{"read", "create"}, false); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(src, "source")
	writeSample(t, file, []byte("stable"))
	req := copyRequest(t, a, "linked", "source", "out", true)
	if err := os.Link(file, filepath.Join(src, "hard")); err != nil {
		t.Fatal(err)
	}
	runChange(t, a, req, "access_denied")
	if err := os.Remove(filepath.Join(src, "hard")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{src, dst} {
		cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(dir, "link"), a.State)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	writeSample(t, filepath.Join(a.State, "external"), []byte("private"))
	blocked := copyRequest(t, a, "dest-link", "source", "link/escaped", true)
	runChange(t, a, blocked, "access_denied")
	if _, e := os.Stat(filepath.Join(a.State, "escaped")); !os.IsNotExist(e) {
		t.Fatal("escaped", e)
	}
	blocked.TaskID = "source-link"
	blocked.Parameters = bytes.ReplaceAll(blocked.Parameters, []byte(`"source":"source"`), []byte(`"source":"link/external"`))
	blocked.Parameters = bytes.ReplaceAll(blocked.Parameters, []byte("link/escaped"), []byte("out"))
	runChange(t, a, blocked, "access_denied")
	if files, err := os.ReadDir(dst); err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	req = copyRequest(t, a, "bound", "source", "out", true)
	runChange(t, a, req, "completed")
	req.Resources = []string{"output", "work"}
	runChange(t, a, req, "task_conflict")
	req.Resources = []string{"work", "output", "other"}
	runChange(t, a, req, "invalid_request")
	req.Resources = []string{"work", "work"}
	runChange(t, a, req, "invalid_request")
}
