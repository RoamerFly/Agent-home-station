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

func transferCopy(t *testing.T, req tooltask.Request, id string, u any) tooltask.Request {
	t.Helper()
	var args map[string]json.RawMessage
	if e := json.Unmarshal(req.Parameters, &args); e != nil {
		t.Fatal(e)
	}
	args["transfer"], _ = json.Marshal(u)
	req.Parameters, _ = json.Marshal(args)
	req.TaskID = id
	return req
}
func nextCopy(t *testing.T, req tooltask.Request, r tooltask.Receipt, prefix []byte) (tooltask.Request, copyTransfer) {
	t.Helper()
	var p changeSpec
	if tooltask.Decode(r.Continuation, &p) != nil || p.Transfer == nil || p.Transfer.Offset != int64(len(prefix)) || r.Progress.Processed != p.Transfer.Offset || p.Transfer.Abort || p.Transfer.Probe {
		t.Fatalf("bad position %s", r.Continuation)
	}
	if len(prefix) > 0 && (p.Transfer.Prefix != sumBytes(prefix) || len(r.Artifacts) != 1 || r.Artifacts[0].Ref != "staged" || r.Artifacts[0].SHA256 != p.Transfer.Prefix) {
		t.Fatal("bad prefix")
	}
	req.TaskID += "-next"
	req.Parameters = r.Continuation
	return req, *p.Transfer
}

func TestResumeCopy(t *testing.T) {
	for _, cross := range []bool{false, true} {
		a, src, dst := setupCopy(t)
		if !cross {
			a, src = setupChanges(t)
			dst = src
		}
		data := bytes.Repeat([]byte{0, 255, 27}, 900000)
		target := filepath.Join(dst, "out")
		writeSample(t, filepath.Join(src, "in"), data)
		base := copyRequest(t, a, "initial", "in", "out", cross)
		x := copyTransfer{ID: "example", Total: int64(len(data)), PageBytes: 65}
		req := transferCopy(t, base, "initial", x)
		r := runChange(t, a, req, "partial")
		if !runChange(t, a, req, "partial").Reused {
			t.Fatal("repeated page")
		}
		req, x = nextCopy(t, req, r, data[:65])
		x.PageBytes = 1300001
		req = transferCopy(t, req, "second", x)
		r = runChange(t, a, req, "partial")
		stale := req
		stale.TaskID = "stale"
		runChange(t, a, stale, "resource_changed")
		if _, e := os.Stat(target); !os.IsNotExist(e) {
			t.Fatal("partial destination")
		}
		req, x = nextCopy(t, req, r, data[:1300066])
		x.Probe = true
		probe := transferCopy(t, req, "probe", x)
		probeResult := runChange(t, a, probe, "partial")
		final, u := nextCopy(t, probe, probeResult, data[:1300066])
		u.PageBytes = 9223372036854775807
		final = transferCopy(t, final, "last", u)
		result := runChange(t, a, final, "completed")
		if result.Progress.Processed != int64(len(data)) || len(result.Artifacts) != 1 || result.Artifacts[0].SHA256 != sumBytes(data) {
			t.Fatal(result)
		}
		var effective changeSpec
		if tooltask.Decode(result.Effective, &effective) != nil || effective.Transfer.PageBytes != u.PageBytes || effective.Bytes != int64(len(data))-u.Offset {
			t.Fatal("lost request size")
		}
		if b, e := os.ReadFile(target); e != nil || !bytes.Equal(b, data) {
			t.Fatal(e)
		}
		writeSample(t, target, []byte("other"))
		if !runChange(t, a, final, "completed").Reused {
			t.Fatal("replayed")
		}
		if b, e := os.ReadFile(target); e != nil || string(b) != "other" {
			t.Fatal(e)
		}
		probe.TaskID = "closed"
		runChange(t, a, probe, "upload_closed")
		folder, _ := a.uploadFolder(x.ID)
		if _, e := os.Stat(filepath.Join(folder, "payload")); !os.IsNotExist(e) {
			t.Fatal("payload retained")
		}
	}
}
func TestResumeCopyBinding(t *testing.T) {
	a, src, dst := setupCopy(t)
	f := filepath.Join(src, "original")
	writeSample(t, f, []byte("12345678"))
	if err := os.Mkdir(filepath.Join(dst, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	base := copyRequest(t, a, "first", "original", "folder/out", true)
	x := copyTransfer{ID: "pages", Total: 8, PageBytes: 3}
	req := transferCopy(t, base, "first", x)
	r := runChange(t, a, req, "partial")
	next, x := nextCopy(t, req, r, []byte("123"))
	cross := next
	cross.TaskID = "redirect"
	cross.Parameters = bytes.ReplaceAll(next.Parameters, []byte("folder/out"), []byte("folder/different"))
	runChange(t, a, cross, "resource_changed")
	bad := x
	bad.Prefix = strings.Repeat("a", 64)
	runChange(t, a, transferCopy(t, next, "changed-prefix", bad), "resource_changed")
	if e := os.Rename(filepath.Join(dst, "folder"), filepath.Join(dst, "old")); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(dst, "folder"), 0700); e != nil {
		t.Fatal(e)
	}
	runChange(t, a, next, "resource_changed")
	writeSample(t, f, []byte("87654321"))
	runChange(t, a, transferCopy(t, next, "new-source", x), "resource_changed")
	if e := os.Remove(f); e != nil {
		t.Fatal(e)
	}
	x.Abort = true
	runChange(t, a, transferCopy(t, next, "discard", x), "cancelled")
	folder, _ := a.uploadFolder(x.ID)
	if _, e := os.Stat(filepath.Join(folder, "payload")); !os.IsNotExist(e) {
		t.Fatal("discard failed", e)
	}
}

func TestResumeCopyCrash(t *testing.T) {
	for _, point := range []string{"append_chunk", "append_confirmed", "prepared", "output_published"} {
		t.Run(point, func(t *testing.T) {
			a, src, dst := setupCopy(t)
			data := bytes.Repeat([]byte("abcdef"), 500001)
			writeSample(t, filepath.Join(src, "in"), data)
			base := copyRequest(t, a, "start", "in", "out", true)
			u := copyTransfer{ID: "copy", Total: int64(len(data)), PageBytes: 53}
			start := transferCopy(t, base, "start", u)
			next, x := nextCopy(t, start, runChange(t, a, start, "partial"), data[:53])
			x.PageBytes = int64(len(data))
			if strings.HasPrefix(point, "append_") {
				x.PageBytes = 1300000
			}
			req := transferCopy(t, next, "interrupted", x)
			raw, _ := json.Marshal(req)
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPublicationProcess$")
			cmd.Env = append(os.Environ(), "AHS_TEST_PUBLISH_CHILD="+a.State, "AHS_TEST_TREE_REQUEST="+string(raw), "AHS_TEST_PUBLISH_STOP="+point)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			log, err := cmd.CombinedOutput()
			var stopped *exec.ExitError
			if !errors.As(err, &stopped) || stopped.ExitCode() != 72 {
				t.Fatalf("unexpected child %v %s", err, log)
			}
			control := tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: req.TaskID, Tool: ID, Action: "recover"}
			want := "in_progress_or_unknown"
			if point == "prepared" {
				want = "not_published"
			}
			if point == "output_published" {
				want = "completed"
			}
			runChange(t, a, control, want)
			if point != "output_published" {
				if _, e := os.Stat(filepath.Join(dst, "out")); !os.IsNotExist(e) {
					t.Fatal("published early", e)
				}
				u.Probe = true
				probe := transferCopy(t, base, "probe", u)
				prefix := 53
				if point == "append_confirmed" {
					prefix += 1300000
				}
				finish, y := nextCopy(t, probe, runChange(t, a, probe, "partial"), data[:prefix])
				y.PageBytes = int64(len(data))
				runChange(t, a, transferCopy(t, finish, "finish", y), "completed")
			}
			if b, e := os.ReadFile(filepath.Join(dst, "out")); e != nil || !bytes.Equal(b, data) {
				t.Fatal(e)
			}
			folder, _ := a.uploadFolder(x.ID)
			if _, e := os.Stat(filepath.Join(folder, "payload")); !os.IsNotExist(e) {
				t.Fatal("orphan", e)
			}
		})
	}
}
func TestResumeCopyControls(t *testing.T) {
	for _, mode := range []string{"cancel", "revoke-source", "revoke-target", "tampered", "changed", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			a, src, dst := setupCopy(t)
			data := bytes.Repeat([]byte("synthetic"), 350000)
			filepathIn := filepath.Join(src, "in")
			writeSample(t, filepathIn, data)
			base := copyRequest(t, a, "first", "in", "out", true)
			u := copyTransfer{ID: "parts", Total: int64(len(data)), PageBytes: 109}
			start := transferCopy(t, base, "first", u)
			next, x := nextCopy(t, start, runChange(t, a, start, "partial"), data[:109])
			x.PageBytes = 1800001
			next = transferCopy(t, next, "continue", x)
			folder, _ := a.uploadFolder(u.ID)
			payload := filepath.Join(folder, "payload")
			target := filepath.Join(dst, "out")
			u.Probe = true
			probe := transferCopy(t, base, "probe", u)
			switch mode {
			case "tampered":
				writeSample(t, payload, bytes.Repeat([]byte("x"), 109))
				runChange(t, a, probe, "resource_changed")
				runChange(t, a, next, "resource_changed")
			case "changed":
				if e := os.Rename(filepathIn, filepathIn+".bak"); e != nil {
					t.Fatal(e)
				}
				writeSample(t, filepathIn, data)
				runChange(t, a, probe, "resource_changed")
				runChange(t, a, next, "resource_changed")
			case "blocked":
				writeSample(t, target, []byte("external"))
				runChange(t, a, next, "already_exists")
				if b, e := os.ReadFile(target); e != nil || string(b) != "external" {
					t.Fatal("overwrote", e)
				}
				nextCopy(t, probe, runChange(t, a, probe, "partial"), data[:109])
			default:
				norm, _, err := normalizeChange(next)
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
				triggered := false
				svc.Resolve = func(r tooltask.Request) (tooltask.Plan, error) {
					return a.resolveChange(w, r, nil, "approved", svc.Store, func(point string) {
						if point != "append_chunk" || triggered {
							return
						}
						triggered = true
						if mode == "cancel" {
							runChange(t, a, tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: r.TaskID, Tool: ID, Action: "cancel"}, "in_progress_or_unknown")
						} else {
							root := "work"
							if mode == "revoke-target" {
								root = "output"
							}
							if err := a.Change(root, "", nil, true); err != nil {
								t.Fatal(err)
							}
						}
					})
				}
				receipt := svc.Run(t.Context(), norm)
				if !triggered || receipt.Progress.Processed > 109 {
					t.Fatal(receipt)
				}
				if mode == "cancel" {
					if receipt.State != "cancelled" {
						t.Fatal(receipt)
					}
					nextCopy(t, probe, runChange(t, a, probe, "partial"), data[:109])
					if st, e := os.Stat(payload); e != nil || st.Size() != 109 {
						t.Fatal(st, e)
					}
				} else {
					if receipt.ErrorCode != "access_denied" {
						t.Fatal(receipt)
					}
					runChange(t, a, probe, "access_denied")
				}
			}
			if mode != "blocked" {
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatal("unexpected output")
				}
			}
			old, e := a.CleanupUpload(t.Context(), u.ID, "")
			if e != nil || old.Removed || old.Bytes < 109 || old.Confirmation == "" {
				t.Fatal(old, e)
			}
			done, e := a.CleanupUpload(t.Context(), u.ID, old.Confirmation)
			if e != nil || !done.Removed {
				t.Fatal(e)
			}
			if _, e = os.Stat(payload); !os.IsNotExist(e) {
				t.Fatal("payload retained")
			}
			if b, e := os.ReadFile(filepathIn); e != nil || !bytes.Equal(b, data) {
				t.Fatal("source changed", e)
			}
		})
	}
}
func TestResumeCopyArguments(t *testing.T) {
	a, src, dst := setupCopy(t)
	writeSample(t, filepath.Join(src, "file"), []byte("1234"))
	base := copyRequest(t, a, "initial", "file", "out", true)
	for _, bad := range []any{nil, []string{"id"}, map[string]any{"id": "t"}, map[string]any{"id": "t", "total_bytes": 4, "page_bytes": 0},
		copyTransfer{ID: "../invalid", Total: 4, PageBytes: 2}, copyTransfer{ID: "t", Total: 4, Offset: 2, PageBytes: 1},
		copyTransfer{ID: "t", Total: 4, PageBytes: 1, Abort: true, Probe: true}, copyTransfer{ID: "t", Total: 4, PageBytes: -1}} {
		runChange(t, a, transferCopy(t, base, "bad", bad), "invalid_request")
	}
	runChange(t, a, transferCopy(t, base, "size", map[string]any{"id": "t", "total_bytes": 6}), "resource_changed")
	printReq := transferCopy(t, base, "default", map[string]any{"id": "d", "total_bytes": 4})
	r := runChange(t, a, printReq, "completed")
	var p changeSpec
	if tooltask.Decode(r.Effective, &p) != nil || p.Transfer.PageBytes != 8<<20 || r.Progress.Processed != 4 {
		t.Fatal(r)
	}
	writeSample(t, filepath.Join(src, "zero"), nil)
	zero := copyRequest(t, a, "empty", "zero", "copy", true)
	runChange(t, a, transferCopy(t, zero, "empty", map[string]any{"id": "empty", "total_bytes": 0}), "completed")
	if st, e := os.Stat(filepath.Join(dst, "copy")); e != nil || st.Size() != 0 {
		t.Fatal(e)
	}
}
