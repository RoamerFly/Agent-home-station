package projecttask

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/tooltask"
)

func crashRequest(a Access, kind string) tooltask.Request {
	in := []byte("新文件内容")
	before := sumBytes([]byte("original"))
	switch kind {
	case "delete":
		return recycleReq(a, "write", "示例.txt", before, "")
	case "restore":
		return recycleReq(a, "write", "示例.txt", before, "drop")
	case "create":
		return changeRequest(a, "write", "server_write", map[string]string{"path": "示例.txt", "content": string(in)})
	case "upload":
		u := transfer("publish", in)
		u.Offset, u.Prefix = 4, sumBytes(in[:4])
		return uploadRequest(a, "write", "server_edit", "示例.txt", before, u, in[4:])
	default:
		return changeRequest(a, "write", "server_edit", map[string]string{"path": "示例.txt", "expected_sha256": before, "content": string(in)})
	}
}

func TestPublicationProcess(t *testing.T) {
	state := os.Getenv("AHS_TEST_PUBLISH_CHILD")
	if state == "" {
		return
	}
	a := Access{State: state, Caller: "local-owner"}
	input := crashRequest(a, os.Getenv("AHS_TEST_PUBLISH_TYPE"))
	if raw := os.Getenv("AHS_TEST_TREE_REQUEST"); raw != "" {
		input = tooltask.Request{}
		if tooltask.Decode([]byte(raw), &input) != nil {
			t.Fatal("invalid child request")
		}
	}
	req, body, err := normalizeChange(input)
	if err != nil {
		t.Fatal(err)
	}
	w, err := a.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	svc, err := a.changeService("approved", w, body)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Store.Close()
	svc.Resolve = func(r tooltask.Request) (tooltask.Plan, error) {
		return a.resolveChange(w, r, body, "approved", svc.Store, func(point string) {
			if point == os.Getenv("AHS_TEST_PUBLISH_STOP") {
				os.Exit(72)
			}
		})
	}
	t.Fatal("publication process did not exit", svc.Run(context.Background(), req))
}

func crashDuringPublish(t *testing.T, kind, stop string) (Access, string, tooltask.Request) {
	t.Helper()
	a, root := setupChanges(t)
	file := filepath.Join(root, "示例.txt")
	if kind != "create" {
		writeSample(t, file, []byte("original"))
	}
	if kind == "delete" || kind == "restore" {
		if err := a.Change("work", root, []string{"read", "delete", "restore"}, false); err != nil {
			t.Fatal(err)
		}
		if kind == "restore" {
			runChange(t, a, recycleReq(a, "drop", "示例.txt", sumBytes([]byte("original")), ""), "completed")
		}
	}
	if kind == "upload" {
		in := []byte("新文件内容")
		runChange(t, a, uploadRequest(a, "begin", "server_edit", "示例.txt", sumBytes([]byte("original")), transfer("publish", in), in[:4]), "partial")
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPublicationProcess$")
	cmd.Env = append(os.Environ(), "AHS_TEST_PUBLISH_CHILD="+a.State, "AHS_TEST_PUBLISH_TYPE="+kind, "AHS_TEST_PUBLISH_STOP="+stop)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	log, err := cmd.CombinedOutput()
	var stopped *exec.ExitError
	if !errors.As(err, &stopped) || stopped.ExitCode() != 72 {
		t.Fatalf("child exit %v %s", err, log)
	}
	control := tooltask.Request{Protocol: 1, Caller: a.Caller, Tool: ID, TaskID: "write", Action: "status"}
	runChange(t, a, control, "in_progress_or_unknown")
	control.Action = "recover"
	return a, file, control
}

func TestPublicationRecovery(t *testing.T) {
	for _, kind := range []string{"create", "edit", "upload"} {
		for _, point := range []string{"prepared", "original_moved", "output_published", "backup_disposed"} {
			if kind == "create" && point == "original_moved" {
				continue
			}
			t.Run(kind+"-"+point, func(t *testing.T) {
				a, file, control := crashDuringPublish(t, kind, point)
				complete := point == "output_published" || point == "backup_disposed"
				want := "not_published"
				if complete {
					want = "completed"
				}
				if point == "original_moved" {
					if _, err := os.Stat(file); !os.IsNotExist(err) {
						t.Fatal("unexpected rollback on status", err)
					}
				}
				wrong, err := a.ChangeTask(t.Context(), control, "", "wrong")
				if err != nil || wrong.ErrorCode != "resource_changed" {
					t.Fatal(wrong, err)
				}
				r := runChange(t, a, control, want)
				if !r.Reused {
					t.Fatal("not an original task")
				}
				got, err := os.ReadFile(file)
				if complete {
					if err != nil || string(got) != "新文件内容" || len(r.Artifacts) != 1 || r.Artifacts[0].SHA256 != sumBytes(got) || r.Progress.Processed != r.Progress.Total {
						t.Fatal(r, err)
					}
				} else if kind == "create" {
					if !os.IsNotExist(err) {
						t.Fatal("published untouched create", err)
					}
				} else if err != nil || string(got) != "original" {
					t.Fatal("original not restored", err)
				}
				if files, _ := filepath.Glob(filepath.Join(filepath.Dir(file), stagingPrefix+"*")); len(files) > 0 {
					t.Fatal(files)
				}
				if kind == "upload" {
					if !complete {
						req := crashRequest(a, kind)
						req.TaskID = "new-last"
						runChange(t, a, req, "completed")
					}
					folder, _ := a.uploadFolder("publish")
					if _, err := os.Stat(filepath.Join(folder, "payload")); !os.IsNotExist(err) {
						t.Fatal("payload retained")
					}
				}
				writeSample(t, file, []byte("later"))
				runChange(t, a, control, want)
				runChange(t, a, crashRequest(a, kind), want)
				if got, e := os.ReadFile(file); e != nil || string(got) != "later" {
					t.Fatal("replayed over later work", e)
				}
			})
		}
	}
}

func TestPublicationUncertain(t *testing.T) {
	for _, change := range []string{"changed-backup", "changed-stage", "other-target", "same-bytes", "changed-output", "same-output", "revoke"} {
		t.Run(change, func(t *testing.T) {
			point := "original_moved"
			if change == "changed-output" || change == "same-output" {
				point = "output_published"
			}
			a, file, req := crashDuringPublish(t, "edit", point)
			backups, _ := filepath.Glob(filepath.Join(filepath.Dir(file), stagingPrefix+"*-original"))
			if len(backups) != 1 {
				t.Fatal(backups)
			}
			backup := backups[0]
			stage := backup[:len(backup)-len("-original")]
			want := "in_progress_or_unknown"
			switch change {
			case "changed-backup":
				writeSample(t, backup, []byte("later"))
			case "changed-stage":
				writeSample(t, stage, []byte("changed"))
			case "other-target", "changed-output":
				writeSample(t, file, []byte("unrelated"))
			case "same-bytes":
				writeSample(t, file, []byte("original"))
			case "same-output":
				if e := os.Rename(file, file+".other"); e != nil {
					t.Fatal(e)
				}
				writeSample(t, file, []byte("新文件内容"))
			case "revoke":
				if e := a.Change("work", "", nil, true); e != nil {
					t.Fatal(e)
				}
				want = "access_denied"
			}
			before, _ := os.ReadFile(file)
			old, _ := os.ReadFile(backup)
			runChange(t, a, req, want)
			if got, e := os.ReadFile(backup); e != nil || !bytes.Equal(got, old) {
				t.Fatal("lost backup", e)
			}
			if got, _ := os.ReadFile(file); !bytes.Equal(got, before) {
				t.Fatal("overwrote target")
			}
		})
	}
}

func TestPublicationRenameIdentity(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "old")
	staged := filepath.Join(dir, "replacement")
	writeSample(t, original, []byte("old"))
	writeSample(t, staged, []byte("replacement"))
	sample := func(name string) (string, windows.ByHandleFileInformation) {
		f, e := os.Open(name)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		var info windows.ByHandleFileInformation
		if e = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); e != nil {
			t.Fatal(e)
		}
		token, e := renameToken(f)
		if e != nil {
			t.Fatal(e)
		}
		return token, info
	}
	first, old := sample(original)
	next, before := sample(staged)
	if e := os.Rename(original, original+".backup"); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(staged, original); e != nil {
		t.Fatal(e)
	}
	current, after := sample(original)
	t.Logf("same file index %t, creation time changed %t, inherited prior creation %t", before.FileIndexLow == after.FileIndexLow && before.FileIndexHigh == after.FileIndexHigh, before.CreationTime != after.CreationTime, after.CreationTime == old.CreationTime)
	if first == next || next != current {
		t.Fatal("identity changed across publication")
	}
}
