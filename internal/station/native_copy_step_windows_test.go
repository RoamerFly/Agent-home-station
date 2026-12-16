package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

func TestNativeCopySteps(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_NATIVE_PREVIEW_ROOT to a project tool build")
	}
	f := registeredCreatorFixture(t, "bilibili")
	tools := f.handler.chat.projectTools
	tools.options.CatalogDirectory = filepath.Join(root, "publictools")
	row := localProjectToolByID(t, f, projecttask.ID)
	data, _ := json.Marshal(row["native_project"])
	var v projectReview
	if json.Unmarshal(data, &v) != nil || v.Candidate == nil || !v.Candidate.CanTransfer {
		t.Fatal(row)
	}
	d := projectDecision{Action: "approve", Review: v.Review, Targets: []string{"station", "bilibili"}, Writes: map[string][]string{"station": {"server_copy", "copy_directory", "recursive"}, "bilibili": {"server_copy"}}}
	if code, out := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, out)
	}
	turn := func(trace string) *localToolSet { return recycleTurn(t, f, "station", trace) }
	x := turn("first-copy")
	type args = map[string]any
	query := func(op string, p args) args {
		raw := localWorkspaceToolCall(t, x, nativeQueryName, args{"operation": op, "parameters": p})
		var q projecttask.QueryReply
		if json.Unmarshal([]byte(raw), &q) != nil || q.State != "completed" {
			t.Fatal(raw)
		}
		return q.Result.(args)
	}
	content := []byte("abcdefghijk")
	src := recycleFile(t, x, "original.txt", content)
	read := query("server_read", args{"path": "original.txt", "length": 0, "include_sha256": true})
	first := func(id string) tooltask.Receipt {
		return recycleReceipt(t, x, args{"operation": "server_copy", "parameters": args{"source": "original.txt", "path": id + ".txt", "resource_version": read["resource_version"], "expected_sha256": read["file_sha256"], "transfer": args{"id": id, "total_bytes": len(content), "page_bytes": 2}}}, "partial")
	}
	file := first("parts")
	if file.Progress.Processed != 2 {
		t.Fatal(file)
	}
	step := args{"task_id": file.TaskID, "action": "continue_copy", "page_bytes": 3}
	denyDirectoryCall(t, recycleTurn(t, f, "bilibili", "cross"), nativeTaskName, step)
	denyDirectoryCall(t, x, nativeTaskName, args{"task_id": file.TaskID, "action": "continue_copy", "page_entries": 3})
	second := recycleReceipt(t, turn("continue"), step, "partial")
	if second.Progress.Processed != 5 {
		t.Fatal(second)
	}
	probe := recycleReceipt(t, turn("probe"), args{"action": "probe_copy", "task_id": file.TaskID}, "partial")
	if probe.Progress.Processed != 5 {
		t.Fatal(probe)
	}
	owner := args{"revision": x.native.approval.Revision, "caller": "station", "action": "probe_copy", "task_id": file.TaskID}
	if code, out := f.request("POST", projectTasksRoute, owner, true); code != 200 || out["state"] != "partial" {
		t.Fatalf("owner probe: %d %#v", code, out)
	}
	owner["action"] = "continue_copy"
	if code, _ := f.request("POST", projectTasksRoute, owner, true); code != 409 {
		t.Fatal("owner route mutated copy")
	}
	last := recycleReceipt(t, turn("finish"), args{"task_id": second.TaskID, "action": "continue_copy", "page_bytes": 6}, "completed")
	if b, e := os.ReadFile(filepath.Join(filepath.Dir(src), "parts.txt")); e != nil || string(b) != string(content) {
		t.Fatal(last, e)
	}
	abort := first("discard")
	recycleReceipt(t, turn("abort"), args{"task_id": abort.TaskID, "action": "abort_copy"}, "cancelled")
	if _, e := os.Stat(filepath.Join(filepath.Dir(src), "discard.txt")); !os.IsNotExist(e) {
		t.Fatal("aborted copy published")
	}
	folder := stationTreeFolder(t, x, "tree")
	for _, name := range []string{"one", "two", "three"} {
		if e := os.WriteFile(filepath.Join(folder, name), content, 0600); e != nil {
			t.Fatal(e)
		}
	}
	tree := query("server_copy_preview", args{"path": "tree", "recursive": true})
	begin := func(id string) tooltask.Receipt {
		p := args{"path": id, "batch": args{"id": id, "page_entries": 1}}
		for _, k := range []string{"source", "resource_version", "expected_sha256", "directory"} {
			p[k] = tree[k]
		}
		return recycleReceipt(t, x, args{"operation": "server_copy", "parameters": p}, "partial")
	}
	a := begin("tree-copy")
	recycleReceipt(t, turn("finish-tree"), args{"task_id": a.TaskID, "action": "continue_copy", "page_entries": 4}, "completed")
	if b, e := os.ReadFile(filepath.Join(filepath.Dir(src), "tree-copy", "three")); e != nil || string(b) != string(content) {
		t.Fatal("tree copy", e)
	}
	a = begin("retired-tree")
	b := recycleReceipt(t, turn("next-tree"), args{"task_id": a.TaskID, "action": "continue_copy"}, "partial")
	file = first("retired-file")
	if code, out := f.request("PUT", nativeProjectRoute, projectDecision{Action: "disable", Revision: x.native.approval.Revision}, true); code != 200 {
		t.Fatal(code, out)
	}
	denyDirectoryCall(t, x, nativeTaskName, args{"task_id": b.TaskID, "action": "continue_copy"})
	current, e := tools.readProjectApproval()
	if e != nil {
		t.Fatal(e)
	}
	history := func(action, id, token string, want int) args {
		t.Helper()
		code, out := f.request("POST", retiredProjectRoute, args{"action": action, "revision": current.Revision, "caller": "station", "task_id": id, "confirmation": token}, true)
		if code != want {
			t.Fatal(code, out)
		}
		return out
	}
	later := history("preview", b.TaskID, "", 200)
	if later["cleanup"] != nil || later["initial_task_id"] != a.TaskID {
		t.Fatalf("missing first task: %#v", later)
	}
	for _, id := range []string{a.TaskID, file.TaskID} {
		preview := history("preview", id, "", 200)
		review, ok := preview["cleanup"].(args)
		if !ok {
			t.Fatal(preview)
		}
		token := review["confirmation"].(string)
		history("cleanup", b.TaskID, token, 409)
		if history("cleanup", id, token, 200)["cleanup"].(args)["removed"] != true {
			t.Fatal("not cleaned")
		}
		history("cleanup", id, token, 409)
	}
	for _, name := range []string{src, filepath.Join(folder, "one")} {
		if b, e := os.ReadFile(name); e != nil || string(b) != string(content) {
			t.Fatal("source changed", e)
		}
	}
}
