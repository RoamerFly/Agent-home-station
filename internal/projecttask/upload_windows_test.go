package projecttask

import (
	"bytes"
	"context"
	"encoding/base64"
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

func uploadRequest(a Access, task, op, file, expected string, u uploadSpec, chunk []byte) tooltask.Request {
	args := map[string]any{"path": file, "upload": u, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(chunk)}
	if expected != "" {
		args["expected_sha256"] = expected
	}
	return changeRequest(a, task, op, args)
}
func transfer(id string, all []byte) uploadSpec {
	return uploadSpec{ID: id, Total: int64(len(all)), SHA256: sumBytes(all)}
}
func nextUpload(t *testing.T, r tooltask.Receipt, prefix []byte) uploadSpec {
	t.Helper()
	var args struct {
		Upload uploadSpec `json:"upload"`
	}
	if json.Unmarshal(r.Continuation, &args) != nil || r.Progress.Processed != int64(len(prefix)) || args.Upload.Offset != int64(len(prefix)) || args.Upload.Prefix != sumBytes(prefix) || len(r.Artifacts) != 1 || r.Artifacts[0].Ref != "staged" || r.Artifacts[0].SHA256 != sumBytes(prefix) {
		t.Fatalf("wrong continuation %+v: %s", r, r.Continuation)
	}
	return args.Upload
}

func TestUploadCommitAndReplay(t *testing.T) {
	a, root := setupChanges(t)
	data := bytes.Repeat([]byte{0, 254, 1, 255, 7}, 920001)
	u := transfer("bin", data)
	const first = 1100001
	const second = 3845614
	call := func(task string, u uploadSpec, chunk []byte) tooltask.Request {
		return uploadRequest(a, task, "server_write", "新建.bin", "", u, chunk)
	}
	req := call("part1", u, data[:first])
	r := runChange(t, a, req, "partial")
	if r.Progress.Total != u.Total || r.Reused {
		t.Fatal(r)
	}
	next := nextUpload(t, r, data[:first])
	if !runChange(t, a, req, "partial").Reused {
		t.Fatal("replayed first chunk")
	}
	runChange(t, a, call("duplicate", u, data[:first]), "resource_changed")
	stale := next
	stale.Prefix = strings.Repeat("0", 64)
	runChange(t, a, call("wrong-prefix", stale, []byte("x")), "resource_changed")
	stale = next
	stale.Offset++
	runChange(t, a, call("wrong-offset", stale, []byte("x")), "resource_changed")
	next = nextUpload(t, runChange(t, a, call("part2", next, data[first:second]), "partial"), data[:second])
	file := filepath.Join(root, "新建.bin")
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("published early", e)
	}
	bad := bytes.Clone(data[second:])
	bad[0]++
	runChange(t, a, call("incorrect", next, bad), "resource_changed")
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("published corrupt content", e)
	}
	last := call("part3", next, data[second:])
	done := runChange(t, a, last, "completed")
	if len(done.Artifacts) != 1 || done.Artifacts[0].SHA256 != u.SHA256 || done.Progress.Processed != u.Total {
		t.Fatal(done)
	}
	if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, data) {
		t.Fatal(err)
	}
	folder, _ := a.uploadFolder(u.ID)
	if _, e := os.Stat(filepath.Join(folder, "payload")); !os.IsNotExist(e) {
		t.Fatal("staging not reclaimed")
	}
	writeSample(t, file, []byte("newer"))
	if !runChange(t, a, last, "completed").Reused {
		t.Fatal("published twice")
	}
	if got, e := os.ReadFile(file); e != nil || string(got) != "newer" {
		t.Fatal("replay overwrote target", e)
	}
}

func TestUploadProbeAndInterruptedAppend(t *testing.T) {
	a, root := setupChanges(t)
	data := []byte("中文与跨页的修改")
	before := []byte("原始内容")
	target := filepath.Join(root, "文档.txt")
	writeSample(t, target, before)
	u := transfer("text", data)
	req := func(task string, u uploadSpec, chunk []byte) tooltask.Request {
		return changeRequest(a, task, "server_edit", map[string]any{"path": "文档.txt", "offset": 3, "length": 6, "expected_sha256": sumBytes(before), "upload": u, "content": string(chunk)})
	}
	first := runChange(t, a, req("one", u, data[:6]), "partial")
	folder, _ := a.uploadFolder(u.ID)
	file := filepath.Join(folder, "payload")
	pending, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pending.Write([]byte("unacknowledged")); err != nil {
		t.Fatal(err)
	}
	pending.Close()
	probe := u
	probe.Probe = true
	checked := runChange(t, a, req("probe", probe, nil), "partial")
	next := nextUpload(t, checked, data[:6])
	if !bytes.Equal(checked.Continuation, first.Continuation) {
		t.Fatal("lost prior position")
	}
	if got, e := os.ReadFile(file); e != nil || !bytes.Equal(got, data[:6]) {
		t.Fatal("torn append not discarded", e)
	}
	if got, e := os.ReadFile(target); e != nil || !bytes.Equal(got, before) {
		t.Fatal("modified before commit", e)
	}
	writeSample(t, target, []byte("外部改动"))
	runChange(t, a, req("conflict", next, data[6:]), "resource_changed")
	if got, e := os.ReadFile(target); e != nil || string(got) != "外部改动" {
		t.Fatal("overwrote change", e)
	}
	writeSample(t, target, before)
	runChange(t, a, req("last", next, data[6:]), "completed")
	if got, e := os.ReadFile(target); e != nil || string(got) != "原"+string(data)+"容" {
		t.Fatal("patch result", e, string(got))
	}
}

func TestUploadIsolationAndAbort(t *testing.T) {
	owner, root := setupChanges(t)
	a := Access{owner.State, "douyin", "mine"}
	other := Access{owner.State, "douyin", "other"}
	for _, app := range []Access{a, other} {
		if err := app.Change("work", "", []string{"create"}, false); err != nil {
			t.Fatal(err)
		}
	}
	data := []byte("two separate pieces")
	u := transfer("shared", data)
	first := uploadRequest(a, "first", "server_write", "item", "", u, data[:5])
	next := nextUpload(t, runChange(t, a, first, "partial"), data[:5])
	last := uploadRequest(a, "last", "server_write", "item", "", next, data[5:])
	runChange(t, other, last, "resource_changed")
	runChange(t, a, uploadRequest(a, "retarget", "server_write", "else", "", next, data[5:]), "resource_changed")
	altered, e := a.ChangeTask(t.Context(), last, "", "new-program")
	if e != nil || altered.ErrorCode != "resource_changed" {
		t.Fatal("accepted different exe", e, altered)
	}
	abort := next
	abort.Abort = true
	stop := uploadRequest(a, "stop", "server_write", "item", "", abort, nil)
	runChange(t, a, stop, "cancelled")
	if !runChange(t, a, stop, "cancelled").Reused {
		t.Fatal("cancel replay")
	}
	folder, _ := a.uploadFolder(u.ID)
	if _, e = os.Stat(filepath.Join(folder, "payload")); !os.IsNotExist(e) {
		t.Fatal("payload leaked")
	}
	last.TaskID = "after-stop"
	runChange(t, a, last, "upload_closed")
	u.ID = "revoked"
	next = nextUpload(t, runChange(t, a, uploadRequest(a, "another", "server_write", "item", "", u, data[:5]), "partial"), data[:5])
	if e = a.Change("work", "", nil, true); e != nil {
		t.Fatal(e)
	}
	last = uploadRequest(a, "finish", "server_write", "item", "", next, data[5:])
	runChange(t, a, last, "access_denied")
	if e = a.Change("work", "", []string{"create"}, false); e != nil {
		t.Fatal(e)
	}
	runChange(t, a, last, "resource_changed")
	if _, e = os.Stat(filepath.Join(root, "item")); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}

func TestUploadTamper(t *testing.T) {
	for _, kind := range []string{"payload", "position", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			a, root := setupChanges(t)
			data := []byte("upload-data")
			u := transfer("case", data)
			next := nextUpload(t, runChange(t, a, uploadRequest(a, "first", "server_write", "out", "", u, data[:4]), "partial"), data[:4])
			folder, _ := a.uploadFolder(u.ID)
			file := filepath.Join(folder, "payload")
			switch kind {
			case "payload":
				writeSample(t, file, []byte("evil"))
			case "position":
				writeSample(t, filepath.Join(folder, "position.json"), []byte("{}"))
			case "hardlink":
				if e := os.Link(file, filepath.Join(root, "link")); e != nil {
					t.Fatal(e)
				}
			}
			r, e := a.ChangeTask(t.Context(), uploadRequest(a, "last", "server_write", "out", "", next, data[4:]), "", "approved")
			if e != nil || r.State != "failed" || r.ErrorCode != "resource_changed" && r.ErrorCode != "access_denied" {
				t.Fatal(e, r)
			}
			if _, e = os.Stat(filepath.Join(root, "out")); !os.IsNotExist(e) {
				t.Fatal("published damaged transfer", e)
			}
		})
	}
}

// Exit a disposable process while it holds both the transfer lock and an
// unacknowledged append. A new process must not infer a commit from length.
func TestUploadCrashResume(t *testing.T) {
	body := bytes.Repeat([]byte{0, 254, 3, 7}, 900000)
	u := transfer("crash", body)
	const start = 43
	if state := os.Getenv("AHS_TEST_UPLOAD_CHILD_STATE"); state != "" {
		a := Access{State: state, Caller: "local-owner"}
		u.Offset, u.Prefix = start, sumBytes(body[:start])
		req, data, e := normalizeChange(uploadRequest(a, "crashed", "server_write", "safe.bin", "", u, body[start:len(body)-5]))
		if e != nil {
			t.Fatal(e)
		}
		w, e := a.snapshot()
		if e != nil {
			t.Fatal(e)
		}
		svc, e := a.changeService("approved", w, data)
		if e != nil {
			t.Fatal(e)
		}
		defer svc.Store.Close()
		resolve := svc.Resolve
		svc.Resolve = func(req tooltask.Request) (tooltask.Plan, error) {
			plan, e := resolve(req)
			execute := plan.Execute
			plan.Execute = func(ctx context.Context, checkpoint func(tooltask.Progress) error) tooltask.Outcome {
				return execute(ctx, func(p tooltask.Progress) error {
					folder, _ := a.uploadFolder(u.ID)
					if info, err := os.Stat(filepath.Join(folder, "payload")); err == nil && info.Size() > start {
						os.Exit(73)
					}
					return checkpoint(p)
				})
			}
			return plan, e
		}
		t.Fatal("child should have stopped before return", svc.Run(t.Context(), req))
	}
	a, root := setupChanges(t)
	first := runChange(t, a, uploadRequest(a, "start", "server_write", "safe.bin", "", u, body[:start]), "partial")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestUploadCrashResume$")
	cmd.Env = append(os.Environ(), "AHS_TEST_UPLOAD_CHILD_STATE="+a.State)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	log, err := cmd.CombinedOutput()
	var stopped *exec.ExitError
	if !errors.As(err, &stopped) || stopped.ExitCode() != 73 {
		t.Fatalf("child exit %v %s", err, log)
	}
	folder, _ := a.uploadFolder(u.ID)
	if info, err := os.Stat(filepath.Join(folder, "payload")); err != nil || info.Size() <= start {
		t.Fatal("fixture lacked uncommitted bytes", err)
	}
	if _, err := os.Stat(filepath.Join(root, "safe.bin")); !os.IsNotExist(err) {
		t.Fatal("premature commit", err)
	}
	runChange(t, a, tooltask.Request{Protocol: 1, Caller: a.Caller, Tool: ID, Action: "status", TaskID: "crashed"}, "in_progress_or_unknown")
	u.Probe = true
	probe := runChange(t, a, uploadRequest(a, "probe", "server_write", "safe.bin", "", u, nil), "partial")
	if !bytes.Equal(first.Continuation, probe.Continuation) {
		t.Fatal("wrong recovered checkpoint")
	}
	next := nextUpload(t, probe, body[:start])
	runChange(t, a, uploadRequest(a, "resume", "server_write", "safe.bin", "", next, body[start:]), "completed")
	if got, e := os.ReadFile(filepath.Join(root, "safe.bin")); e != nil || !bytes.Equal(got, body) {
		t.Fatal("wrong recovery", e)
	}
}

func TestUploadCancelBeforePublish(t *testing.T) {
	for _, action := range []string{"cancel", "revoke"} {
		t.Run(action, func(t *testing.T) {
			a, root := setupChanges(t)
			before := []byte("keep original")
			writeSample(t, filepath.Join(root, "out"), before)
			data := bytes.Repeat([]byte{1, 2, 3}, 900000)
			start := uploadRequest(a, "first", "server_edit", "out", sumBytes(before), transfer("commit", data), data[:700001])
			u := nextUpload(t, runChange(t, a, start, "partial"), data[:700001])
			final := uploadRequest(a, "final", "server_edit", "out", sumBytes(before), u, data[700001:])
			req, chunk, e := normalizeChange(final)
			if e != nil {
				t.Fatal(e)
			}
			w, e := a.snapshot()
			if e != nil {
				t.Fatal(e)
			}
			svc, e := a.changeService("approved", w, chunk)
			if e != nil {
				t.Fatal(e)
			}
			defer svc.Store.Close()
			resolve := svc.Resolve
			fired := false
			svc.Resolve = func(req tooltask.Request) (tooltask.Plan, error) {
				plan, e := resolve(req)
				execute := plan.Execute
				plan.Execute = func(ctx context.Context, checkpoint func(tooltask.Progress) error) tooltask.Outcome {
					return execute(ctx, func(p tooltask.Progress) error {
						pending, _ := filepath.Glob(filepath.Join(root, stagingPrefix+"*"))
						if !fired && len(pending) > 0 {
							fired = true
							if action == "revoke" {
								if e := a.Change("work", "", nil, true); e != nil {
									t.Fatal(e)
								}
							} else {
								r := runChange(t, a, tooltask.Request{Protocol: 1, Caller: a.Caller, Tool: ID, Action: "cancel", TaskID: req.TaskID}, "in_progress_or_unknown")
								if !r.CancelRequested {
									t.Fatal(r)
								}
							}
						}
						return checkpoint(p)
					})
				}
				return plan, e
			}
			result := svc.Run(t.Context(), req)
			if !fired || action == "cancel" && result.State != "cancelled" || action == "revoke" && result.State != "rejected" {
				t.Fatal(action, result)
			}
			if got, e := os.ReadFile(filepath.Join(root, "out")); e != nil || !bytes.Equal(got, before) {
				t.Fatal("overwrote original", e)
			}
			if action == "cancel" {
				final.TaskID = "continue"
				runChange(t, a, final, "completed")
				if got, e := os.ReadFile(filepath.Join(root, "out")); e != nil || !bytes.Equal(got, data) {
					t.Fatal("failed resume", e)
				}
			}
		})
	}
}

func TestUploadRejectInvalid(t *testing.T) {
	a, root := setupChanges(t)
	u := transfer("bad", []byte("a"))
	for _, bad := range []any{nil, map[string]any{}, map[string]any{"id": "../bad", "total_bytes": 2, "sha256": u.SHA256}, map[string]any{"id": "bad", "total_bytes": 1, "sha256": u.SHA256, "offset": -1}, u} {
		req := changeRequest(a, "bad", "server_write", map[string]any{"path": "out", "content": "too long", "upload": bad})
		runChange(t, a, req, "invalid_request")
	}
	if files, e := os.ReadDir(root); e != nil || len(files) != 0 {
		t.Fatal("invalid became one-shot write", e)
	}
}
