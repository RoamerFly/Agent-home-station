package projecttask

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/tooltask"
)

func TestProcessSubmissionContract(t *testing.T) {
	a, _ := selectWorkspace(t)
	valid := map[string]any{"source": "project", "directory": treeSpec{Recursive: true, Entries: 2},
		"resource_version": strings.Repeat("e", 64), "expected_sha256": strings.Repeat("d", 64),
		"program": "tests/test.py", "args": []string{"private synthetic input"}}
	req := changeRequest(a, "execute1", ProcessRun, valid)
	normalized, data, err := normalizeChange(req)
	var spec processSpec
	if err != nil || tooltask.Decode(normalized.Parameters, &spec) != nil || spec.Seconds != 60 || bytes.Contains(normalized.Parameters, []byte("synthetic")) || !bytes.Contains(data, []byte("synthetic")) {
		t.Fatal("bad command persistence", err, spec)
	}
	runChange(t, a, req, "access_denied")
	for _, invalid := range []map[string]any{
		{"program": "../test.py"}, {"source": "."}, {"program": "test.bat"}, {"program": "C:/test.exe"}, {"program": "dir\\.\\test.exe"},
		{"source": ".git"}, {"program": ".env.py"}, {"args": []string{"a\x00b"}}, {"shell": "cmd.exe"}, {"args_sha256": spec.Arguments},
		{"directory": treeSpec{Entries: 2}}, {"expected_sha256": "s"}, {"resource_version": "?"}, {"directory": nil},
		{"timeout_seconds": 0}, {"timeout_seconds": -1}, {"timeout_seconds": nil}, {"timeout_seconds": 1.2}, {"timeout_seconds": int64(9223372037)},
	} {
		p := maps.Clone(valid)
		maps.Copy(p, invalid)
		if _, _, err := normalizeChange(changeRequest(a, "x", ProcessRun, p)); err == nil {
			t.Fatalf("invalid accepted %+v", invalid)
		}
	}
}

func TestProcessStageAndGrant(t *testing.T) {
	a, root := selectWorkspace(t)
	rights := []string{"list", "read", "recursive", "execute"}
	if err := a.Change("work", root, rights, false); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "代码")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "check.py")
	writeSample(t, file, []byte("print(10)"))
	grant := Access{State: a.State, Caller: "bilibili", Session: "a1"}
	if err := grant.Change("work", "", rights, false); err != nil {
		t.Fatal(err)
	}
	preview := query(t, grant, "server_copy_preview", map[string]any{"path": "代码", "recursive": true}, "completed").Result.(map[string]any)
	p := map[string]any{"source": "代码", "program": "check.py", "timeout_seconds": 500}
	for _, key := range []string{"resource_version", "expected_sha256", "directory"} {
		p[key] = preview[key]
	}
	req := changeRequest(grant, "run", ProcessRun, p)
	norm, data, e := normalizeChange(req)
	var spec processSpec
	if e != nil || json.Unmarshal(norm.Parameters, &spec) != nil || spec.Seconds != 500 {
		t.Fatal(e, spec)
	}
	w, e := grant.snapshot()
	if e != nil {
		t.Fatal(e)
	}
	plan, e := grant.resolveProcess(w, norm, data, "approved", nil)
	if e != nil || !plan.Check() {
		t.Fatal(e)
	}
	dir := t.TempDir()
	if e := stageProgram(w, req, w.roots["work"], spec, dir, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	writeSample(t, filepath.Join(dir, "work", "check.py"), []byte("print(20)"))
	if b, e := os.ReadFile(file); e != nil || string(b) != "print(10)" {
		t.Fatal("source was modified")
	}
	if bytes.HasPrefix(projectRunner, []byte("Source-only")) {
		r := runChange(t, grant, req, "runner_unavailable")
		if r.Process != nil || len(r.Artifacts) > 0 {
			t.Fatal("manufactured exit status")
		}
		if !runChange(t, grant, req, "runner_unavailable").Reused {
			t.Fatal("started twice")
		}
	}
	p["program"] = "absent.exe"
	runChange(t, grant, changeRequest(grant, "absent", ProcessRun, p), "access_denied")
	writeSample(t, file, []byte("print(11)"))
	req.TaskID = "stale"
	runChange(t, grant, req, "resource_changed")
	if e = grant.Change("work", "", rights[:3], false); e != nil || plan.Check() {
		t.Fatal("revoked plan still usable")
	}
	req.TaskID = "withdrawn"
	runChange(t, grant, req, "access_denied")
}
