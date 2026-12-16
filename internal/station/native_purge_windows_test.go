package station

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
)

func purgeStationSetup(t *testing.T, fault bool) (*localHomeFixture, string, string) {
	t.Helper()
	f, dir, marker := treeStationSetup(t, fault, false)
	raw, _ := json.Marshal(localProjectToolByID(t, f, projecttask.ID)["native_project"])
	var v projectReview
	if json.Unmarshal(raw, &v) != nil || v.Candidate == nil || !v.Candidate.CanPurge {
		t.Fatal(string(raw))
	}
	d := projectDecision{Action: "approve", Revision: v.Revision, Review: v.Review, Targets: []string{"station", "bilibili", "douyin"}, Writes: map[string][]string{
		"station":  {"permanent_file", "permanent_recursive", "delete_directory", "recursive"},
		"bilibili": {"permanent_directory", "delete_directory", "recursive"},
		"douyin":   {"permanent_file"},
	}}
	if code, _ := f.request("PUT", nativeProjectRoute, d, true); code != 409 {
		t.Fatal("recursion without permanent directory grant", code)
	}
	d.Writes["station"] = []string{"permanent_file", "permanent_directory", "permanent_recursive"}
	if code, out := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, out)
	}
	return f, dir, marker
}

func purgeQuery(path string, file, recursive bool) recycleArgs {
	q := recycleArgs{"path": path, "permanent": true, "recursive": recursive}
	if file {
		q["file"] = true
	}
	return q
}
func purgeInput(page projecttask.QueryReply) recycleArgs {
	r := page.Result.(recycleArgs)
	p := recycleArgs{"path": r["path"], "permanent": true, "expected_sha256": r["expected_sha256"], "confirmation": r["confirmation"]}
	if d := r["directory"]; d != nil {
		p["directory"] = d
	}
	return recycleArgs{"operation": "server_delete", "parameters": p}
}
func TestNativeProjectPurge(t *testing.T) {
	f, dir, _ := purgeStationSetup(t, false)
	turn := func(trace string) *localToolSet { return recycleTurn(t, f, "station", trace) }
	x := turn("main")
	bili := recycleTurn(t, f, "bilibili", "empty")
	dy := recycleTurn(t, f, "douyin", "files")
	for _, host := range []*localToolSet{x, bili, dy} {
		list, e := host.List(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		schemas := map[string]string{}
		for _, v := range list {
			schemas[v.Name] = string(v.InputSchema)
		}
		q, c := schemas[nativeQueryName], schemas[nativeChangeName]
		if !json.Valid([]byte(q)) || !json.Valid([]byte(c)) || !strings.Contains(q, "permanent") || !strings.Contains(c, "confirmation") || strings.Contains(c, "restore_id") || strings.Contains(c, "directory") != (host != dy) || strings.Contains(q, `"file"`) != (host != bili) {
			t.Fatal(q, c)
		}
	}
	name := "数据.bin"
	data := []byte{0, 1, 255, 7}
	file := recycleFile(t, x, name, data)
	copy := recycleFile(t, dy, name, data)
	q := purgeQuery(name, true, false)
	denyDirectoryCall(t, bili, nativeQueryName, directoryQuery(q))
	denyDirectoryCall(t, dy, nativeQueryName, directoryQuery(purgeQuery(name, false, false)))
	denyDirectoryCall(t, x, nativeQueryName, directoryQuery(recycleArgs{"path": name, "recursive": false}))
	denyDirectoryCall(t, x, nativeChangeName, recycleInput(name, controlSHA(data), ""))
	preview := directoryPage(t, x, q, "completed")
	req := purgeInput(preview)
	denyDirectoryCall(t, bili, nativeChangeName, req)
	recycleReceipt(t, dy, req, "resource_changed")
	if b, e := os.ReadFile(copy); e != nil || !bytes.Equal(b, data) {
		t.Fatal("cross scope", e)
	}
	invalid := purgeInput(preview)
	delete(invalid["parameters"].(recycleArgs), "confirmation")
	denyDirectoryCall(t, x, nativeChangeName, invalid)
	if e := os.WriteFile(file, []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	recycleReceipt(t, turn("stale"), req, "resource_changed")
	if b, e := os.ReadFile(file); e != nil || string(b) != "new" {
		t.Fatal("wrong file", e)
	}
	preview = directoryPage(t, x, q, "completed")
	req = purgeInput(preview)
	revoked := turn("revoke")
	count := 0
	revoked.modelGuard = func(ctx context.Context) error {
		count++
		if count >= 3 {
			return errDirectoryDenied
		}
		return ctx.Err()
	}
	denyDirectoryCall(t, revoked, nativeChangeName, req)
	if b, e := os.ReadFile(file); e != nil || string(b) != "new" || count < 3 {
		t.Fatal("removed after denial", count, e)
	}
	done := recycleReceipt(t, x, req, "completed")
	if _, e := os.Stat(file); !os.IsNotExist(e) || len(done.Manifest) != 1 || len(done.Artifacts) != 0 || done.Progress.Processed != 1 {
		t.Fatal(done, e)
	}
	recycleFile(t, x, name, data)
	retry := recycleReceipt(t, x, req, "needs_review")
	if retry.TaskID != done.TaskID {
		t.Fatal("changed duplicate task", retry)
	}
	recycleReceipt(t, turn("duplicate"), recycleArgs{"task_id": retry.TaskID}, "completed")
	if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) {
		t.Fatal("duplicate deleted replacement", e)
	}
	denyDirectoryCall(t, x, nativeChangeName, recycleInput(name, controlSHA(data), done.TaskID))
	name = "目录"
	empty := stationTreeFolder(t, bili, name)
	denyDirectoryCall(t, bili, nativeQueryName, directoryQuery(purgeQuery(name, false, true)))
	emptyPage := directoryPage(t, bili, purgeQuery(name, false, false), "completed")
	recycleReceipt(t, bili, purgeInput(emptyPage), "completed")
	if _, e := os.Stat(empty); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	folder := stationTreeFolder(t, x, name)
	if e := os.Mkdir(filepath.Join(folder, "子"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(folder, "子", "内容.bin"), data, 0600); e != nil {
		t.Fatal(e)
	}
	q = purgeQuery(name, false, true)
	q["limit"] = 1
	page := directoryPage(t, x, q, "partial")
	next := page.Continuation.(recycleArgs)
	next["limit"] = 9000
	tail := directoryPage(t, x, next, "completed")
	if tail.Result.(recycleArgs)["confirmation"] != page.Result.(recycleArgs)["confirmation"] || tail.Result.(recycleArgs)["limit"] != float64(9000) {
		t.Fatal(tail)
	}
	drop := purgeInput(tail)
	denyDirectoryCall(t, bili, nativeChangeName, drop)
	denyDirectoryCall(t, dy, nativeChangeName, drop)
	result := recycleReceipt(t, turn("drop-tree"), drop, "completed")
	if _, e := os.Stat(folder); !os.IsNotExist(e) || len(result.Manifest) != 3 || result.Manifest[0].Path != "子/内容.bin" || result.Manifest[2].Path != "." || result.Progress.Processed != 3 {
		t.Fatal(result, e)
	}
	f = localRestartChat(t, f)
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	history := turn("history")
	lookup := recycleReceipt(t, history, recycleArgs{"task_id": result.TaskID}, "completed")
	if !reflect.DeepEqual(lookup.Manifest, result.Manifest) {
		t.Fatal("lost manifest")
	}
	if code, out := f.request("PUT", nativeProjectRoute, projectDecision{Action: "disable", Revision: history.native.approval.Revision}, true); code != 200 {
		t.Fatal(code, out)
	}
	current, e := f.handler.chat.projectTools.readProjectApproval()
	if e != nil {
		t.Fatal(e)
	}
	code, view := f.request("POST", retiredProjectRoute, recycleArgs{"revision": current.Revision, "caller": "station", "task_id": result.TaskID, "action": "preview"}, true)
	if code != 200 || view["permanent"] != true || view["backup"] != nil || len(view["confirmed"].([]any)) != 3 {
		t.Fatal(code, view)
	}
}

func TestNativeProjectPurgeInterrupted(t *testing.T) {
	f, dir, marker := purgeStationSetup(t, true)
	turn := func(trace string) *localToolSet { return recycleTurn(t, f, "station", trace) }
	for _, test := range []struct {
		phase, want string
		single      bool
		count       int
	}{
		{"prepared", "not_deleted", true, 0}, {"purge_unlinked", "in_progress_or_unknown", true, 0}, {"purge_confirmed", "completed", true, 1}, {"purge_confirmed", "partial", false, 1},
	} {
		name := "fixture-" + test.want
		task := turn("crash-" + test.want)
		path := ""
		if test.single {
			path = recycleFile(t, task, name, []byte("test"))
		} else {
			path = stationTreeFolder(t, task, name)
			for _, child := range []string{"a", "b"} {
				if e := os.WriteFile(filepath.Join(path, child), []byte(child), 0600); e != nil {
					t.Fatal(e)
				}
			}
		}
		req := purgeInput(directoryPage(t, task, purgeQuery(name, test.single, !test.single), "completed"))
		if e := os.WriteFile(marker, []byte(test.phase), 0600); e != nil {
			t.Fatal(e)
		}
		denyDirectoryCall(t, task, nativeChangeName, req)
		if e := os.Remove(marker); e != nil {
			t.Fatal(e)
		}
		id := task.run.Operations[0].Target
		if !test.single {
			f = localRestartChat(t, f)
			f.handler.chat.projectTools.options.CatalogDirectory = dir
		}
		status := recycleArgs{"task_id": id}
		r := recycleReceipt(t, turn("lookup-"+test.want), status, "in_progress_or_unknown")
		if len(r.Manifest) != test.count {
			t.Fatal(r)
		}
		recoverReq := recycleArgs{"task_id": id, "action": "recover"}
		denied := turn("deny-" + test.want)
		checks := 0
		denied.modelGuard = func(ctx context.Context) error {
			checks++
			if checks > 1 {
				return errDirectoryDenied
			}
			return ctx.Err()
		}
		denyDirectoryCall(t, denied, nativeTaskName, recoverReq)
		if checks < 2 {
			t.Fatal("missing challenge")
		}
		recycleReceipt(t, turn("pending-"+test.want), status, "in_progress_or_unknown")
		got := recycleReceipt(t, turn("recover-"+test.want), recoverReq, test.want)
		recycleReceipt(t, turn("repeat-"+test.want), recoverReq, test.want)
		if len(got.Manifest) != test.count || got.Progress.Processed != int64(test.count) {
			t.Fatal(got)
		}
		if test.single {
			if _, e := os.Stat(path); os.IsNotExist(e) != (test.phase != "prepared") {
				t.Fatal(test, e)
			}
		} else {
			if b, e := os.ReadFile(filepath.Join(path, "a")); e != nil || string(b) != "a" || got.Manifest[0].Path != "b" {
				t.Fatal("recovery resumed deletion", e)
			}
			var next struct {
				Operation string      `json:"operation"`
				Params    recycleArgs `json:"parameters"`
			}
			if json.Unmarshal(got.Continuation, &next) != nil || next.Operation != "server_delete_preview" {
				t.Fatal(got)
			}
			fresh := turn("continue")
			recycleReceipt(t, fresh, req, "resource_changed")
			current := directoryPage(t, fresh, next.Params, "completed")
			completed := recycleReceipt(t, turn("renewed"), purgeInput(current), "completed")
			if len(completed.Manifest) != 2 {
				t.Fatal(completed)
			}
		}
	}
}

func TestNativeProjectPurgeModel(t *testing.T) {
	f, _, _ := purgeStationSetup(t, false)
	x := recycleTurn(t, f, "station", "setup")
	name := "model.bin"
	path := recycleFile(t, x, name, []byte("synthetic"))
	q := purgeQuery(name, true, false)
	page := directoryPage(t, x, q, "completed")
	expected := page.Result.(recycleArgs)
	calls := 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return &syntheticObservationModel{call: func(ctx context.Context, _ string, turns []map[string]string, tools []mcptools.Tool) (string, error) {
			calls++
			switch calls {
			case 1:
				return localToolCall("discover_tools", recycleArgs{"query": nativeQueryName}), nil
			case 2:
				if !hasTool(tools, nativeQueryName) {
					return "", errors.New("missing query")
				}
				return localToolCall(nativeQueryName, directoryQuery(q)), nil
			case 3:
				history := localModelHistory(turns)
				for _, field := range []string{"expected_sha256", "confirmation"} {
					if !strings.Contains(history, expected[field].(string)) {
						return "", errors.New("missing preview data")
					}
				}
				if _, e := os.Stat(path); e != nil {
					return "", errors.New("preview mutated file")
				}
				return localToolCall("discover_tools", recycleArgs{"query": nativeChangeName}), nil
			case 4:
				if !hasTool(tools, nativeChangeName) {
					return "", errors.New("missing change")
				}
				return localToolCall(nativeChangeName, purgeInput(page)), nil
			case 5:
				rows, e := x.projectOrigins(ctx, "", 0, 1)
				if e != nil || len(rows) != 1 || !strings.Contains(localModelHistory(turns), rows[0].Target) {
					return "", errors.New("no receipt")
				}
				return `{"action":"reply","messages":["已核对合成文件的永久删除回执"],"reason":"synthetic"}`, nil
			}
			return "", errors.New("unexpected repeat")
		}}, nil
	}
	code, out := localChatSend(f, "model-purge", "用项目开发工具预览并永久删除测试文件 model.bin")
	if code != 200 || calls != 5 {
		t.Fatal(code, calls, out)
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("file present", e)
	}
}

func TestNativeProjectPurgeRevoke(t *testing.T) {
	t.Run("disable", func(t *testing.T) { purgeStop(t, false) })
	t.Run("cancel", func(t *testing.T) { purgeStop(t, true) })
}
func purgeStop(t *testing.T, cancelJob bool) {
	f, _, marker := purgeStationSetup(t, true)
	x := recycleTurn(t, f, "station", "active")
	name := "partial"
	dir := stationTreeFolder(t, x, name)
	for _, file := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	drop := purgeInput(directoryPage(t, x, purgeQuery(name, false, true), "completed"))
	if e := os.WriteFile(marker, []byte("pause_purge"), 0600); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(drop)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, e := x.Call(ctx, nativeChangeName, raw); done <- e }()
	for {
		if _, e := os.Stat(marker + ".ready"); e == nil {
			break
		}
		select {
		case e := <-done:
			t.Fatal("did not pause", e)
		case <-ctx.Done():
			t.Fatal("no checkpoint")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if _, e := os.Stat(filepath.Join(dir, "b")); !os.IsNotExist(e) {
		t.Fatal("not removed", e)
	}
	if cancelJob {
		other := recycleTurn(t, f, "station", "cancel")
		origins, e := other.projectOrigins(ctx, "", 0, 2)
		if e != nil || len(origins) != 1 {
			t.Fatal(origins, e)
		}
		id := origins[0].Target
		r := recycleReceipt(t, other, recycleArgs{"task_id": id, "action": "cancel"}, "in_progress_or_unknown")
		if !r.CancelRequested || len(r.Manifest) != 1 {
			t.Fatal(r)
		}
		if e := os.Remove(marker); e != nil {
			t.Fatal(e)
		}
		select {
		case e := <-done:
			if e != nil {
				t.Fatal(e)
			}
		case <-ctx.Done():
			t.Fatal("cancel stalled")
		}
		result := recycleReceipt(t, recycleTurn(t, f, "station", "check-cancel"), recycleArgs{"task_id": id}, "cancelled")
		if len(result.Manifest) != 1 || result.Manifest[0].Path != "b" {
			t.Fatal(result)
		}
		if b, e := os.ReadFile(filepath.Join(dir, "a")); e != nil || string(b) != "a" {
			t.Fatal("removed after cancel", e)
		}
		return
	}
	if code, out := f.request("PUT", nativeProjectRoute, projectDecision{Action: "disable", Revision: x.native.approval.Revision}, true); code != 200 {
		t.Fatal(code, out)
	}
	if e := os.Remove(marker); e != nil {
		t.Fatal(e)
	}
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("granted after revoke")
		}
	case <-ctx.Done():
		t.Fatal("revoke stalled")
	}
	if b, e := os.ReadFile(filepath.Join(dir, "a")); e != nil || string(b) != "a" {
		t.Fatal("removed after revoke", e)
	}
	approval, e := f.handler.chat.projectTools.readProjectApproval()
	if e != nil {
		t.Fatal(e)
	}
	code, view := f.request("POST", retiredProjectRoute, recycleArgs{"revision": approval.Revision, "caller": "station", "task_id": x.run.Operations[0].Target, "action": "preview"}, true)
	if code != 200 || view["permanent"] != true || view["backup"] != nil || len(view["confirmed"].([]any)) != 1 || view["confirmed"].([]any)[0].(recycleArgs)["path"] != "b" {
		t.Fatal(code, view)
	}
}
