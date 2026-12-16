package projecttask

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"wechat-bot/internal/tooltask"
)

func batchRequest(t *testing.T, r tooltask.Request, id string, b any) tooltask.Request {
	t.Helper()
	var params map[string]any
	if err := json.Unmarshal(r.Parameters, &params); err != nil {
		t.Fatal(err)
	}
	params["batch"] = b
	r.TaskID = id
	r.Parameters, _ = json.Marshal(params)
	return r
}
func batchNext(t *testing.T, req tooltask.Request, r tooltask.Receipt, want int) (tooltask.Request, treeBatch) {
	t.Helper()
	var p changeSpec
	if r.Progress.Unit != "entries" || r.Progress.Processed != int64(want) || r.State != "partial" || tooltask.Decode(r.Continuation, &p) != nil || p.Batch == nil || p.Batch.Offset != want || p.Batch.Abort || p.Batch.Probe || len(p.Batch.Prefix) != 64 || p.Directory == nil || r.Progress.Total != int64(p.Directory.Entries) {
		t.Fatalf("invalid continuation %s %+v", r.Continuation, r)
	}
	req.Parameters = r.Continuation
	return req, *p.Batch
}

func TestTreeBatch(t *testing.T) {
	for _, cross := range []bool{false, true} {
		a, src, dst := setupTreeCopy(t, cross, true)
		writeSample(t, filepath.Join(src, "目录", "a"), nil)
		pre := previewTreeCopy(t, a, true)
		base := treeCopyReq(a, pre, cross)
		start := batchRequest(t, base, "first", treeBatch{ID: "dir", PageEntries: 1})
		r := runChange(t, a, start, "partial")
		next, b := batchNext(t, start, r, 1)
		if len(r.Artifacts) != 0 || !runChange(t, a, start, "partial").Reused {
			t.Fatal(r)
		}
		next.TaskID = "empty"
		r = runChange(t, a, next, "partial")
		second, c := batchNext(t, next, r, 2)
		if b.Prefix == c.Prefix || len(r.Artifacts) != 0 {
			t.Fatal("empty entry lost")
		}
		next.TaskID = "stale"
		runChange(t, a, next, "resource_changed")
		c.PageEntries = 3
		third := batchRequest(t, second, "third", c)
		r = runChange(t, a, third, "partial")
		last, d := batchNext(t, third, r, 5)
		if len(r.Artifacts) != 1 || r.Artifacts[0].Bytes != 10 || d.Prefix != copyPrefix(pre["manifest"].([]tooltask.ManifestEntry)[:5]) {
			t.Fatal(r)
		}
		if _, e := os.Stat(filepath.Join(dst, "副本")); !os.IsNotExist(e) {
			t.Fatal("published early", e)
		}
		probe := batchRequest(t, base, "probe", treeBatch{ID: "dir", PageEntries: 1, Probe: true})
		_, x := batchNext(t, probe, runChange(t, a, probe, "partial"), 5)
		if x.Prefix != d.Prefix {
			t.Fatal(x)
		}
		d.PageEntries = math.MaxInt
		last = batchRequest(t, last, "finish", d)
		r = runChange(t, a, last, "completed")
		if len(r.Manifest) != 6 || r.Progress.Processed != 6 || r.Artifacts[0].SHA256 != pre["expected_sha256"] || !runChange(t, a, last, "completed").Reused {
			t.Fatal(r)
		}
		if b, e := os.ReadFile(filepath.Join(dst, "副本", "嵌套", "sample.bin")); e != nil || !bytes.Equal(b, []byte{0, 1, 255, 127}) {
			t.Fatal(b, e)
		}
		if fi, e := os.Stat(filepath.Join(dst, "副本", "嵌套", "空")); e != nil || !fi.IsDir() {
			t.Fatal(e)
		}
	}
	a, _, _ := setupTreeCopy(t, true, false)
	req := treeCopyReq(a, previewTreeCopy(t, a, false), true)
	runChange(t, a, batchRequest(t, req, "root", map[string]any{"id": "only"}), "completed")
}

func TestTreeBatchCrash(t *testing.T) {
	for _, point := range []string{"append_chunk", "append_confirmed", "tree_copy_entry", "tree_copy_file", "prepared", "tree_copy_published"} {
		t.Run(point, func(t *testing.T) {
			a, _, dst := setupTreeCopy(t, true, true)
			base := treeCopyReq(a, previewTreeCopy(t, a, true), true)
			b := treeBatch{ID: "transfer", PageEntries: 2}
			start := batchRequest(t, base, "first", b)
			next, x := batchNext(t, start, runChange(t, a, start, "partial"), 2)
			if !strings.HasPrefix(point, "append_") {
				x.PageEntries = 5
			}
			req := batchRequest(t, next, "interrupted", x)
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
			want := "not_published"
			if strings.HasPrefix(point, "append_") {
				want = "in_progress_or_unknown"
			}
			if point == "tree_copy_published" {
				want = "completed"
			}
			runChange(t, a, control, want)
			runChange(t, a, control, want)
			if want != "completed" {
				if files, e := os.ReadDir(dst); e != nil || len(files) != 0 {
					t.Fatal(files, e)
				}
				b.Probe = true
				probe := batchRequest(t, base, "probe", b)
				prefix := 2
				if point == "append_confirmed" {
					prefix = 4
				}
				last, y := batchNext(t, probe, runChange(t, a, probe, "partial"), prefix)
				y.PageEntries = 5
				runChange(t, a, batchRequest(t, last, "finish", y), "completed")
			}
			if raw, e := os.ReadFile(filepath.Join(dst, "副本", "内容.txt")); e != nil || string(raw) != "测试" {
				t.Fatal(raw, e)
			}
			folder, _ := a.uploadFolder(b.ID)
			if _, e := os.Stat(filepath.Join(folder, "payload")); !os.IsNotExist(e) {
				t.Fatal("payload not closed", e)
			}
		})
	}
}

func TestTreeBatchControls(t *testing.T) {
	for _, mode := range []string{"cancel", "revoke-source", "revoke-target", "tamper", "changed", "parent", "conflict", "abort", "bad-offset", "bad-prefix", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			a, src, dst := setupTreeCopy(t, true, true)
			parent := filepath.Join(dst, "收件")
			if e := os.Mkdir(parent, 0700); e != nil {
				t.Fatal(e)
			}
			base := treeCopyReq(a, previewTreeCopy(t, a, true), true)
			base.Parameters = bytes.ReplaceAll(base.Parameters, []byte("副本"), []byte("收件/副本"))
			b := treeBatch{ID: "parts", PageEntries: 2}
			start := batchRequest(t, base, "first", b)
			second, x := batchNext(t, start, runChange(t, a, start, "partial"), 2)
			second.TaskID = "second"
			b.Probe = true
			probe := batchRequest(t, base, "probe", b)
			folder, _ := a.uploadFolder(b.ID)
			payload := filepath.Join(folder, "payload")
			target := filepath.Join(parent, "副本")
			switch mode {
			case "bad-offset", "bad-prefix", "redirect":
				if mode == "bad-offset" {
					x.Offset++
				}
				if mode == "bad-prefix" {
					x.Prefix = strings.Repeat("0", 64)
				}
				if mode == "redirect" {
					second.Parameters = bytes.ReplaceAll(second.Parameters, []byte("副本"), []byte("其他"))
				}
				runChange(t, a, batchRequest(t, second, "stale", x), "resource_changed")
			case "tamper":
				writeSample(t, payload, []byte("破坏"))
				runChange(t, a, probe, "resource_changed")
				runChange(t, a, second, "resource_changed")
			case "changed":
				writeSample(t, filepath.Join(src, "目录", "嵌套", "sample.bin"), []byte("new"))
				runChange(t, a, second, "resource_changed")
			case "parent":
				if e := os.Rename(parent, parent+"旧"); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(parent, 0700); e != nil {
					t.Fatal(e)
				}
				runChange(t, a, second, "resource_changed")
			case "conflict":
				writeSample(t, target, []byte("external"))
				runChange(t, a, second, "already_exists")
				if raw, e := os.ReadFile(target); e != nil || string(raw) != "external" {
					t.Fatal(raw, e)
				}
			case "abort":
				if e := os.Rename(filepath.Join(src, "目录"), filepath.Join(src, "旧目录")); e != nil {
					t.Fatal(e)
				}
				x.Abort = true
				runChange(t, a, batchRequest(t, second, "abort", x), "cancelled")
				if _, e := os.Stat(payload); !os.IsNotExist(e) {
					t.Fatal(e)
				}
			default:
				norm, _, e := normalizeChange(second)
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
						if point != "append_chunk" || hit {
							return
						}
						hit = true
						if mode == "cancel" {
							runChange(t, a, tooltask.Request{Protocol: 1, Caller: a.Caller, TaskID: r.TaskID, Tool: ID, Action: "cancel"}, "in_progress_or_unknown")
						} else {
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
				if !hit || r.Progress.Processed > 2 {
					t.Fatal(r)
				}
				if mode == "cancel" {
					if r.State != "cancelled" {
						t.Fatal(r)
					}
					batchNext(t, probe, runChange(t, a, probe, "partial"), 2)
					if st, e := os.Stat(payload); e != nil || st.Size() != 6 {
						t.Fatal(st, e)
					}
				} else {
					if r.ErrorCode != "access_denied" {
						t.Fatal(r)
					}
					runChange(t, a, probe, "access_denied")
					check, e := a.CleanupUpload(t.Context(), b.ID, "")
					if e != nil || check.Confirmation == "" {
						t.Fatal(check, e)
					}
					if removed, e := a.CleanupUpload(t.Context(), b.ID, check.Confirmation); e != nil || !removed.Removed {
						t.Fatal(removed, e)
					}
				}
			}
			if mode != "conflict" {
				if _, e := os.Stat(target); !os.IsNotExist(e) {
					t.Fatal("published", e)
				}
			}
		})
	}
}
func TestTreeBatchArgs(t *testing.T) {
	a, _, _ := setupTreeCopy(t, true, true)
	req := treeCopyReq(a, previewTreeCopy(t, a, true), true)
	for _, bad := range []any{nil, map[string]any{}, map[string]any{"id": "x", "page_entries": 0}, map[string]any{"id": "x", "offset": 5, "prefix_sha256": strings.Repeat("0", 64)}, map[string]any{"id": "x", "offset": 1}, map[string]any{"id": "x", "abort": true, "probe": true}, map[string]any{"id": "x", "page_bytes": 1}} {
		if _, _, e := normalizeChange(batchRequest(t, req, "bad", bad)); !errors.Is(e, tooltask.ErrInvalid) {
			t.Fatal(bad, e)
		}
	}
	var p map[string]any
	if e := json.Unmarshal(req.Parameters, &p); e != nil {
		t.Fatal(e)
	}
	delete(p, "directory")
	req.Parameters, _ = json.Marshal(p)
	if _, _, e := normalizeChange(batchRequest(t, req, "bad", treeBatch{ID: "x", PageEntries: 2})); !errors.Is(e, tooltask.ErrInvalid) {
		t.Fatal(e)
	}
}
