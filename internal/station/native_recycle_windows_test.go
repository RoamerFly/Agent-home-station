package station

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

type recycleArgs = map[string]any

func stationRecycleFixture(t *testing.T, faults bool) (*localHomeFixture, string, string) {
	t.Helper()
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("use a clean project tool build")
	}
	dir := t.TempDir()
	marker := ""
	if faults {
		marker = controlFixtureBuild(t, root, dir)
	} else if err := os.CopyFS(filepath.Join(dir, projecttask.ID), os.DirFS(filepath.Join(root, "publictools", projecttask.ID))); err != nil {
		t.Fatal(err)
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	row := localProjectToolByID(t, f, projecttask.ID)
	data, _ := json.Marshal(row["native_project"])
	var v projectReview
	if json.Unmarshal(data, &v) != nil || v.Review == "" || v.Candidate == nil || !v.Candidate.CanDelete || !v.Candidate.CanRestore {
		t.Fatal(row)
	}
	d := projectDecision{Action: "approve", Revision: v.Revision, Review: v.Review, Targets: []string{"station", "bilibili", "douyin"}, Writes: map[string][]string{"station": {"server_delete", "server_restore"}, "bilibili": {"server_delete"}, "douyin": {"server_restore"}}}
	if code, out := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, out)
	}
	return f, dir, marker
}
func recycleTurn(t *testing.T, f *localHomeFixture, caller, trace string) *localToolSet {
	t.Helper()
	var x *localToolSet
	if caller == "station" {
		x = noticeToolSet(t, f, trace, true)
	} else {
		x = creatorDirectoryTools(t, f, caller, trace)
	}
	x.bindNativeProject(func() bool { return true })
	return x
}
func recycleFile(t *testing.T, x *localToolSet, name string, data []byte) string {
	t.Helper()
	g, e := x.fileGrant(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(g.Directory, "projects", name)
	if e = os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	return path
}
func recycleInput(name, sha, id string) recycleArgs {
	op := "server_delete"
	p := recycleArgs{"path": name, "expected_sha256": sha}
	if id != "" {
		op = "server_restore"
		p["restore_id"] = id
	}
	return recycleArgs{"operation": op, "parameters": p}
}
func recycleReceipt(t *testing.T, x *localToolSet, input recycleArgs, want string) tooltask.Receipt {
	t.Helper()
	op := nativeChangeName
	if input["task_id"] != nil {
		op = nativeTaskName
	}
	raw := localWorkspaceToolCall(t, x, op, input)
	var r tooltask.Receipt
	if json.Unmarshal([]byte(raw), &r) != nil || r.State != want && r.ErrorCode != want || strings.Contains(raw, "component-tasks") || strings.Contains(raw, "native-project") {
		t.Fatalf("expected %s, got %s", want, raw)
	}
	return r
}

func TestNativeProjectRecycle(t *testing.T) {
	f, dir, _ := stationRecycleFixture(t, false)
	turn := func(trace string) *localToolSet { return recycleTurn(t, f, "station", trace) }
	main := turn("remove")
	bili := recycleTurn(t, f, "bilibili", "drop-bili")
	dy := recycleTurn(t, f, "douyin", "restore-dy")
	for _, tc := range []struct {
		x            *localToolSet
		del, restore bool
	}{{main, true, true}, {bili, true, false}, {dy, false, true}} {
		list, e := tc.x.List(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		schema := ""
		for _, tool := range list {
			if tool.Name == nativeChangeName {
				schema = string(tool.InputSchema)
			}
		}
		if !json.Valid([]byte(schema)) || strings.Contains(schema, "server_delete") != tc.del || strings.Contains(schema, "server_restore") != tc.restore || strings.Contains(schema, "restore_id") != tc.restore || strings.Contains(schema, "permanent") || strings.Contains(schema, "directory") {
			t.Fatal(schema)
		}
	}
	data := bytes.Repeat([]byte{0xff, 0, 2}, 70000)
	sha := controlSHA(data)
	name := "临时文件.bin"
	file := recycleFile(t, main, name, data)
	bfile := recycleFile(t, bili, name, data)
	del := recycleInput(name, sha, "")
	denyDirectoryCall(t, dy, nativeChangeName, del)
	for _, key := range []string{"directory", "confirmation", "permanent", "restore_id", "recursive"} {
		bad := recycleInput(name, sha, "")
		bad["parameters"].(recycleArgs)[key] = true
		denyDirectoryCall(t, main, nativeChangeName, bad)
	}
	recycleReceipt(t, turn("stale"), recycleInput(name, controlSHA([]byte("old")), ""), "resource_changed")
	access, _, err := main.nativeAccess(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Simulate losing the login after the copy is staged.
	blocked := turn("blocked-deletion")
	hit := false
	blocked.native.live = func() bool {
		files, _ := filepath.Glob(filepath.Join(access.State, "component-tasks", projecttask.ID, "trash", "*"))
		if len(files) > 0 {
			hit = true
		}
		return !hit
	}
	denyDirectoryCall(t, blocked, nativeChangeName, del)
	if b, e := os.ReadFile(file); !hit || e != nil || !bytes.Equal(b, data) {
		t.Fatal("revoked deletion", hit, e)
	}
	if files, _ := filepath.Glob(filepath.Join(access.State, "component-tasks", projecttask.ID, "trash", "*")); len(files) > 0 {
		t.Fatal("stale private copy")
	}
	dropped := recycleReceipt(t, main, del, "completed")
	if len(dropped.Artifacts) != 1 || dropped.Artifacts[0].SHA256 != sha || !strings.Contains(string(dropped.Effective), dropped.TaskID) {
		t.Fatal(dropped)
	}
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(bfile); e != nil || !bytes.Equal(b, data) {
		t.Fatal("cross scope")
	}
	backup, e := access.InspectTrash(t.Context(), dropped.TaskID)
	if e != nil || backup.SHA256 != sha || backup.Bytes != int64(len(data)) {
		t.Fatal(backup, e)
	}
	restore := recycleInput(name, sha, dropped.TaskID)
	denyDirectoryCall(t, bili, nativeChangeName, restore)
	denyDirectoryCall(t, dy, nativeChangeName, restore)
	creatorDrop := recycleReceipt(t, bili, del, "completed")
	denyDirectoryCall(t, bili, nativeChangeName, recycleInput(name, sha, creatorDrop.TaskID))
	denyDirectoryCall(t, turn("cross"), nativeChangeName, recycleInput(name, sha, creatorDrop.TaskID))
	if e = os.WriteFile(file, []byte("other"), 0600); e != nil {
		t.Fatal(e)
	}
	recycleReceipt(t, main, del, "needs_review")
	recycleReceipt(t, turn("collision"), restore, "already_exists")
	if b, e := os.ReadFile(file); e != nil || string(b) != "other" {
		t.Fatal("overwrote replacement")
	}
	if err = os.Rename(file, file+".new"); err != nil {
		t.Fatal(err)
	}
	f = localRestartChat(t, f)
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	recycleReceipt(t, turn("inspect"), recycleArgs{"task_id": dropped.TaskID}, "completed")
	recycleReceipt(t, turn("wrong-path"), recycleInput("other.bin", sha, dropped.TaskID), "access_denied")
	blocked = turn("blocked-restore")
	hit = false
	blocked.native.live = func() bool {
		matches, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".ahs-pending-*"))
		if len(matches) > 0 {
			hit = true
		}
		return !hit
	}
	denyDirectoryCall(t, blocked, nativeChangeName, restore)
	if _, e = os.Stat(file); !hit || !os.IsNotExist(e) {
		t.Fatal("restore after logout", hit, e)
	}
	if _, e = access.InspectTrash(t.Context(), dropped.TaskID); e != nil {
		t.Fatal("backup lost", e)
	}
	restored := recycleReceipt(t, turn("restore"), restore, "completed")
	if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) || len(restored.Artifacts) != 1 || restored.Artifacts[0].SHA256 != sha {
		t.Fatal("restore mismatch", e)
	}
	if _, e = access.InspectTrash(t.Context(), dropped.TaskID); e == nil {
		t.Fatal("backup was not consumed")
	}
	recycleReceipt(t, turn("again"), restore, "not_found")
	s := f.handler.chat.projectTools
	if code, out := f.request("PUT", nativeProjectRoute, projectDecision{Action: "disable", Revision: main.native.approval.Revision}, true); code != 200 {
		t.Fatal(code, out)
	}
	current, e := s.readProjectApproval()
	if e != nil {
		t.Fatal(e)
	}
	view := func(caller, id string) recycleArgs {
		code, out := f.request("POST", retiredProjectRoute, recycleArgs{"revision": current.Revision, "caller": caller, "task_id": id, "action": "preview"}, true)
		if code != 200 {
			t.Fatal(code, out)
		}
		return out
	}
	if view("station", dropped.TaskID)["backup"] != nil || view("station", restored.TaskID)["state"] != "completed" {
		t.Fatal("incorrect retired result")
	}
	old, ok := view("bilibili", creatorDrop.TaskID)["backup"].(recycleArgs)
	if !ok || old["sha256"] != sha {
		t.Fatal(old)
	}
	relative := old["relative_to_data"].(string)
	if b, e := os.ReadFile(filepath.Join(s.home.dataDir, relative)); !filepath.IsLocal(relative) || e != nil || !bytes.Equal(b, data) {
		t.Fatal("wrong owner copy", e)
	}
}

func TestNativeProjectRecycleModel(t *testing.T) {
	f, _, _ := stationRecycleFixture(t, false)
	x := recycleTurn(t, f, "station", "setup")
	data := []byte("synthetic")
	name := "model.txt"
	file := recycleFile(t, x, name, data)
	sha := controlSHA(data)
	calls := 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return &syntheticObservationModel{call: func(ctx context.Context, _ string, turns []map[string]string, tools []mcptools.Tool) (string, error) {
			calls++
			switch calls {
			case 1:
				return localToolCall("discover_tools", recycleArgs{"query": nativeChangeName}), nil
			case 2:
				if !hasTool(tools, nativeChangeName) {
					return "", errors.New("missing file schema")
				}
				return localToolCall(nativeChangeName, recycleInput(name, sha, "")), nil
			case 3:
				if _, e := os.Stat(file); !os.IsNotExist(e) {
					return "", errors.New("not deleted")
				}
				rows, e := x.projectOrigins(ctx, "", 0, 1)
				if e != nil || len(rows) != 1 || !strings.Contains(localModelHistory(turns), rows[0].Target) {
					return "", errors.New("no verified task reference")
				}
				return localToolCall(nativeChangeName, recycleInput(name, sha, rows[0].Target)), nil
			case 4:
				if !strings.Contains(localModelHistory(turns), sha) {
					return "", errors.New("no digest")
				}
				return `{"action":"reply","messages":["已核对合成项目文件"],"reason":"synthetic"}`, nil
			}
			return "", errors.New("unexpected repeat")
		}}, nil
	}
	code, out := localChatSend(f, "model-recycle", "用项目开发工具对测试文件先可恢复删除再原位恢复")
	if code != 200 || calls != 4 {
		t.Fatal(code, calls, out)
	}
	if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) {
		t.Fatal(e)
	}
}

// The overlay child pauses before the commit gate, or exits just after the
// affected file changes. No fault switch is compiled into distributed tools.
func TestNativeProjectRecycleInterrupted(t *testing.T) {
	f, dir, marker := stationRecycleFixture(t, true)
	turn := func(trace string) *localToolSet { return recycleTurn(t, f, "station", trace) }
	data := []byte("fixture")
	name := "test.bin"
	del := recycleInput(name, controlSHA(data), "")
	x := turn("cancel-delete")
	file := recycleFile(t, x, name, data)
	access, _, err := x.nativeAccess(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	run := func(point string) {
		if err := os.WriteFile(marker, []byte(point), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run("before_commit")
	raw, _ := json.Marshal(del)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reply := make(chan string, 1)
	go func() {
		v, e := x.Call(ctx, nativeChangeName, raw)
		if e != nil {
			v = e.Error()
		}
		reply <- v
	}()
	deadline := time.After(25 * time.Second)
	for {
		if _, e := os.Stat(marker + ".ready"); e == nil {
			break
		}
		select {
		case v := <-reply:
			t.Fatal("did not pause", v)
		case <-deadline:
			t.Fatal("pause timeout")
		case <-time.After(25 * time.Millisecond):
		}
	}
	other := turn("cancel-request")
	records, e := other.projectOrigins(t.Context(), "", 0, 2)
	if e != nil || len(records) != 1 {
		t.Fatal(records, e)
	}
	if result := recycleReceipt(t, other, recycleArgs{"task_id": records[0].Target, "action": "cancel"}, "in_progress_or_unknown"); !result.CancelRequested {
		t.Fatal(result)
	}
	if err = os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-reply:
		if !strings.Contains(result, `"state":"cancelled"`) {
			t.Fatal(result)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("cancel timeout")
	}
	if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) {
		t.Fatal("cancel lost source", e)
	}
	if matches, _ := filepath.Glob(filepath.Join(access.State, "component-tasks", projecttask.ID, "trash", "*")); len(matches) != 0 {
		t.Fatal("cancel left vault data")
	}
	var id string
	for _, point := range []string{"prepared", "source_removed", "output_published"} {
		req := del
		if point == "output_published" {
			req = recycleInput(name, controlSHA(data), id)
		}
		run(point)
		task := turn("crash-" + point)
		denyDirectoryCall(t, task, nativeChangeName, req)
		if err = os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		id = task.run.Operations[0].Target
		if point == "source_removed" {
			f = localRestartChat(t, f)
			f.handler.chat.projectTools.options.CatalogDirectory = dir
		}
		lookup := recycleArgs{"task_id": id}
		recycleReceipt(t, turn("status-"+point), lookup, "in_progress_or_unknown")
		control := recycleArgs{"task_id": id, "action": "recover"}
		revoked := turn("blocked-" + point)
		checks := 0
		revoked.modelGuard = func(ctx context.Context) error {
			checks++
			if checks >= 2 {
				return errDirectoryDenied
			}
			return ctx.Err()
		}
		denyDirectoryCall(t, revoked, nativeTaskName, control)
		if checks < 2 {
			t.Fatal("missing final challenge", point)
		}
		recycleReceipt(t, turn("unchanged-"+point), lookup, "in_progress_or_unknown")
		want := "completed"
		if point == "prepared" {
			want = "not_deleted"
		}
		got := recycleReceipt(t, turn("recover-"+point), control, want)
		recycleReceipt(t, turn("review-"+point), control, want)
		if point == "source_removed" {
			if _, err = os.Stat(file); !os.IsNotExist(err) {
				t.Fatal("recovered deletion recreated file")
			}
			if _, err = access.InspectTrash(t.Context(), id); err != nil {
				t.Fatal("missing copy", err)
			}
		} else {
			if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) {
				t.Fatal("wrong restored content", point, got, e)
			}
			if matches, _ := filepath.Glob(filepath.Join(access.State, "component-tasks", projecttask.ID, "trash", "*")); len(matches) != 0 {
				t.Fatal("orphaned copy", point)
			}
		}
	}
}
