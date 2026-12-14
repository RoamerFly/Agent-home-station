package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

func TestNativeProjectRun(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("use a project tool with its embedded runtime")
	}
	f := registeredCreatorFixture(t, "bilibili")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(root, "publictools")
	row := localProjectToolByID(t, f, projecttask.ID)
	data, _ := json.Marshal(row["native_project"])
	var v projectReview
	if json.Unmarshal(data, &v) != nil || v.Candidate == nil || !v.Candidate.CanRun || !v.ProcessEnabled {
		t.Fatal(row)
	}
	d := projectDecision{Action: "approve", Review: v.Review, Targets: []string{"station", "bilibili"}, Writes: map[string][]string{"bilibili": {projecttask.ProcessRun, "recursive"}}}
	if code, _ := f.request("PUT", nativeProjectRoute, d, true); code != 409 {
		t.Fatal("creator process grant", code)
	}
	d.Writes = map[string][]string{"station": {projecttask.ProcessRun, "recursive"}}
	if code, out := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, out)
	}
	x := recycleTurn(t, f, "station", "execute")
	bili := recycleTurn(t, f, "bilibili", "no-run")
	tools, err := x.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var run, read bool
	for _, item := range tools {
		switch item.Name {
		case nativeRunName:
			run = json.Valid(item.InputSchema)
		case nativeQueryName:
			read = strings.Contains(string(item.InputSchema), projecttask.ProcessRead)
		case nativeChangeName:
			t.Fatal("execute granted a write tool")
		}
	}
	if !run || !read {
		t.Fatal("missing tools", run, read)
	}
	dir := stationTreeFolder(t, x, "示例")
	code := `import sys,pathlib
pathlib.Path("copy.txt").write_text("temporary")
print("out-"+sys.argv[1])
print("err",file=sys.stderr)
`
	if err = os.WriteFile(filepath.Join(dir, "check.py"), []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	query := func(turn *localToolSet, op string, p recycleArgs) recycleArgs {
		t.Helper()
		text := localWorkspaceToolCall(t, turn, nativeQueryName, recycleArgs{"operation": op, "parameters": p})
		var q projecttask.QueryReply
		if json.Unmarshal([]byte(text), &q) != nil || q.State != "completed" && q.State != "partial" {
			t.Fatal(text)
		}
		return q.Result.(recycleArgs)
	}
	page := query(x, "server_copy_preview", recycleArgs{"path": "示例", "recursive": true})
	p := recycleArgs{"program": "check.py", "args": []string{"synthetic"}, "timeout_seconds": 30}
	for _, key := range []string{"source", "directory", "expected_sha256", "resource_version"} {
		p[key] = page[key]
	}
	denyDirectoryCall(t, bili, nativeRunName, p)
	denyDirectoryCall(t, x, nativeChangeName, recycleArgs{"operation": projecttask.ProcessRun, "parameters": p})
	text := localWorkspaceToolCall(t, x, nativeRunName, p)
	var r tooltask.Receipt
	if json.Unmarshal([]byte(text), &r) != nil || r.State != "completed" || r.Process == nil || r.Process.ExitCode != 0 || strings.Contains(text, "synthetic") {
		t.Fatal(text)
	}
	if _, e := os.Stat(filepath.Join(dir, "copy.txt")); !os.IsNotExist(e) {
		t.Fatal("copy leaked to source", e)
	}
	follow := recycleTurn(t, f, "station", "execute-read")
	recycleReceipt(t, follow, recycleArgs{"task_id": r.TaskID}, "completed")
	denyDirectoryCall(t, follow, nativeTaskName, recycleArgs{"task_id": r.TaskID, "action": "recover"})
	out := recycleArgs{"process_task": r.TaskID, "stream": "stdout", "page_bytes": 4, "encoding": "utf8"}
	if got := query(follow, projecttask.ProcessRead, out); got["content"] != "out-" {
		t.Fatal(got)
	}
	out["stream"] = "stderr"
	if got := query(follow, projecttask.ProcessRead, out); !strings.HasPrefix(got["content"].(string), "err") {
		t.Fatal(got)
	}
	readArgs := recycleArgs{"operation": projecttask.ProcessRead, "parameters": out}
	denyDirectoryCall(t, bili, nativeQueryName, readArgs)
	ownerPage := recycleArgs{"caller": "station", "revision": x.native.approval.Revision, "action": "output", "task_id": r.TaskID, "output": recycleArgs{"stream": "stdout", "offset": 4, "page_bytes": 3}}
	if code, page := f.request("POST", projectTasksRoute, ownerPage, true); code != 200 || page["result"].(recycleArgs)["content"] != "syn" || page["continuation"] == nil {
		t.Fatal(code, page)
	}
	grants := f.handler.chat.grants
	g := grants.View()
	g.Process = false
	if g, err = grants.Save(g); err != nil {
		t.Fatal(err)
	}
	denyDirectoryCall(t, follow, nativeQueryName, readArgs)
	disabled := recycleTurn(t, f, "station", "disabled")
	denyDirectoryCall(t, disabled, nativeRunName, p)
	g.Process = true
	if _, err = grants.Save(g); err != nil {
		t.Fatal(err)
	}
	denyDirectoryCall(t, recycleTurn(t, f, "station", "reopened"), nativeQueryName, readArgs)
	if code, _ := f.request("POST", projectTasksRoute, ownerPage, true); code != 409 {
		t.Fatal("returned old output", code)
	}
}
