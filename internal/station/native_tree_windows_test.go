package station

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
)

func treeStationSetup(t *testing.T, fault, cross bool) (*localHomeFixture, string, string) {
	t.Helper()
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_NATIVE_PREVIEW_ROOT to a clean build")
	}
	dir := t.TempDir()
	marker := ""
	if fault {
		marker = controlFixtureBuild(t, root, dir)
	} else if err := os.CopyFS(filepath.Join(dir, projecttask.ID), os.DirFS(filepath.Join(root, "publictools", projecttask.ID))); err != nil {
		t.Fatal(err)
	}
	var f *localHomeFixture
	targets := []string{"station"}
	grants := map[string][]string{"station": {"delete_directory", "restore_directory", "recursive"}}
	if cross {
		other := os.Getenv("AHS_TREE_OTHER_VOLUME")
		if other == "" {
			t.Skip("provide a temporary directory on a different volume")
		}
		if !filepath.IsAbs(other) || strings.EqualFold(filepath.VolumeName(other), filepath.VolumeName(dir)) {
			t.Fatal("different volume required")
		}
		workspace, err := os.MkdirTemp(other, "station-tree-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(workspace); err != nil {
				t.Error(err)
			}
		})
		f = newLocalHomeFixture(t, filepath.Join(t.TempDir(), "host"), workspace)
		f.login()
		if code, out := f.request("POST", "/api/local/home", recycleArgs{"action": "initialize"}, true); code != 200 {
			t.Fatal(code, out)
		}
	} else {
		f = registeredCreatorFixture(t, "bilibili", "douyin")
		targets = append(targets, "bilibili", "douyin")
		grants["bilibili"] = []string{"delete_directory", "restore_directory"}
		grants["douyin"] = []string{"server_delete", "server_restore"}
	}
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	row := localProjectToolByID(t, f, projecttask.ID)
	raw, _ := json.Marshal(row["native_project"])
	var v projectReview
	if json.Unmarshal(raw, &v) != nil || v.Candidate == nil || !v.Candidate.CanDeleteTree || !v.Candidate.CanRestoreTree {
		t.Fatal(row)
	}
	d := projectDecision{Action: "approve", Revision: v.Revision, Review: v.Review, Targets: targets, Writes: map[string][]string{"station": {"recursive", "server_delete"}}}
	if code, _ := f.request("PUT", nativeProjectRoute, d, true); code != 409 {
		t.Fatal("file grant got recursion", code)
	}
	d.Writes = grants
	if code, out := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, out)
	}
	return f, dir, marker
}

func stationTreeFolder(t *testing.T, x *localToolSet, name string) string {
	t.Helper()
	g, err := x.fileGrant(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(g.Directory, "projects", name)
	if err = os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	return folder
}
func directoryQuery(params recycleArgs) recycleArgs {
	return recycleArgs{"operation": "server_delete_preview", "parameters": params}
}
func directoryPage(t *testing.T, x *localToolSet, params recycleArgs, want string) projecttask.QueryReply {
	t.Helper()
	raw := localWorkspaceToolCall(t, x, nativeQueryName, directoryQuery(params))
	var page projecttask.QueryReply
	if json.Unmarshal([]byte(raw), &page) != nil || page.State != want && page.ErrorCode != want || strings.Contains(raw, "native-project") {
		t.Fatalf("expected %s, got %s", want, raw)
	}
	return page
}
func directoryInput(page projecttask.QueryReply, restore string) recycleArgs {
	result := page.Result.(recycleArgs)
	req := recycleInput(result["path"].(string), result["expected_sha256"].(string), restore)
	req["parameters"].(recycleArgs)["directory"] = result["directory"]
	return req
}

func TestNativeProjectTree(t *testing.T) {
	f, dir, _ := treeStationSetup(t, false, false)
	turn := func(trace string) *localToolSet { return recycleTurn(t, f, "station", trace) }
	main := turn("directory")
	bili := recycleTurn(t, f, "bilibili", "empty-bili")
	dy := recycleTurn(t, f, "douyin", "files")
	for _, x := range []*localToolSet{main, bili, dy} {
		tools, err := x.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		schemas := map[string]string{}
		for _, v := range tools {
			schemas[v.Name] = string(v.InputSchema)
		}
		query, change := schemas[nativeQueryName], schemas[nativeChangeName]
		if !json.Valid([]byte(query)) || !json.Valid([]byte(change)) || strings.Contains(query, "server_delete_preview") != (x != dy) || strings.Contains(change, "directory") != (x != dy) || strings.Contains(change, "delete_directory") || strings.Contains(change, "permanent") {
			t.Fatal(query, change)
		}
	}
	name := "样例"
	params := recycleArgs{"path": name, "recursive": false}
	denyDirectoryCall(t, dy, nativeQueryName, directoryQuery(params))
	denyDirectoryCall(t, bili, nativeQueryName, directoryQuery(recycleArgs{"path": name, "recursive": true}))
	denyDirectoryCall(t, main, nativeQueryName, directoryQuery(recycleArgs{"path": name, "recursive": true, "permanent": true}))
	denyDirectoryCall(t, main, nativeChangeName, recycleInput("file.txt", controlSHA(nil), ""))
	empty := stationTreeFolder(t, bili, name)
	p := directoryPage(t, bili, params, "completed")
	drop := directoryInput(p, "")
	denyDirectoryCall(t, dy, nativeChangeName, drop)
	denied := directoryInput(p, "")
	denied["parameters"].(recycleArgs)["permanent"] = true
	denyDirectoryCall(t, bili, nativeChangeName, denied)
	deleted := recycleReceipt(t, bili, drop, "completed")
	if _, err := os.Stat(empty); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	denyDirectoryCall(t, main, nativeChangeName, directoryInput(p, deleted.TaskID))
	recycleReceipt(t, bili, directoryInput(p, deleted.TaskID), "completed")
	if st, e := os.Stat(empty); e != nil || !st.IsDir() {
		t.Fatal("not restored", e)
	}
	folder := stationTreeFolder(t, main, name)
	if err := os.MkdirAll(filepath.Join(folder, "子目录", "空"), 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte{0, 1, 2, 255, 3}
	file := filepath.Join(folder, "子目录", "二进制.bin")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	directoryPage(t, main, params, "directory_not_empty")
	params["recursive"], params["limit"] = true, 1
	first := directoryPage(t, main, params, "partial")
	if len(first.Result.(recycleArgs)["manifest"].([]any)) != 1 {
		t.Fatal(first)
	}
	next := first.Continuation.(recycleArgs)
	if err := os.WriteFile(file, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	directoryPage(t, main, next, "resource_changed")
	recycleReceipt(t, turn("stale-manifest"), directoryInput(first, ""), "resource_changed")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	first = directoryPage(t, main, params, "partial")
	next = first.Continuation.(recycleArgs)
	next["limit"] = 10000
	second := directoryPage(t, main, next, "completed")
	tail := second.Result.(recycleArgs)
	if tail["limit"] != float64(10000) || tail["offset"] != float64(1) || len(tail["manifest"].([]any)) != 3 || tail["expected_sha256"] != first.Result.(recycleArgs)["expected_sha256"] {
		t.Fatal(second)
	}
	drop = directoryInput(second, "")
	denyDirectoryCall(t, bili, nativeChangeName, drop)
	revoked := turn("revoke-at-move")
	revocations := 0
	revoked.modelGuard = func(ctx context.Context) error {
		revocations++
		if revocations > 1 {
			return errDirectoryDenied
		}
		return ctx.Err()
	}
	denyDirectoryCall(t, revoked, nativeChangeName, drop)
	if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) || revocations < 2 {
		t.Fatal("revocation ignored", e)
	}
	deleted = recycleReceipt(t, main, drop, "completed")
	if _, e := os.Stat(folder); !os.IsNotExist(e) || len(deleted.Manifest) != 4 {
		t.Fatal(e, deleted)
	}
	f = localRestartChat(t, f)
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	lookup := recycleReceipt(t, turn("lookup-tree"), recycleArgs{"task_id": deleted.TaskID}, "completed")
	if !reflect.DeepEqual(lookup.Manifest, deleted.Manifest) {
		t.Fatal("manifest changed")
	}
	restore := directoryInput(second, deleted.TaskID)
	if e := os.Mkdir(folder, 0700); e != nil {
		t.Fatal(e)
	}
	recycleReceipt(t, turn("conflict"), restore, "already_exists")
	if e := os.Rename(folder, folder+"-new"); e != nil {
		t.Fatal(e)
	}
	restored := recycleReceipt(t, turn("restore-tree"), restore, "completed")
	if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) || !reflect.DeepEqual(restored.Manifest, deleted.Manifest) {
		t.Fatal("restore mismatch", e)
	}
	unsafe := stationTreeFolder(t, turn("folder"), "unsafe")
	outside := t.TempDir()
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(unsafe, "link"), outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if e := cmd.Run(); e != nil {
		t.Fatal(e)
	}
	directoryPage(t, turn("junction"), recycleArgs{"path": "unsafe", "recursive": true}, "directory_blocked")

	x := turn("retire")
	latest := directoryPage(t, x, recycleArgs{"path": name, "recursive": true}, "completed")
	archived := recycleReceipt(t, x, directoryInput(latest, ""), "completed")
	s := f.handler.chat.projectTools
	if code, out := f.request("PUT", nativeProjectRoute, projectDecision{Action: "disable", Revision: x.native.approval.Revision}, true); code != 200 {
		t.Fatal(code, out)
	}
	current, err := s.readProjectApproval()
	if err != nil {
		t.Fatal(err)
	}
	code, view := f.request("POST", retiredProjectRoute, recycleArgs{"revision": current.Revision, "caller": "station", "task_id": archived.TaskID, "action": "preview"}, true)
	copy, ok := view["backup"].(recycleArgs)
	if code != 200 || !ok || copy["directory"] != true || copy["sha256"] != latest.Result.(recycleArgs)["expected_sha256"] {
		t.Fatal(code, view)
	}
	relative := copy["relative_to_data"].(string)
	if b, e := os.ReadFile(filepath.Join(s.home.dataDir, relative, "子目录", "二进制.bin")); !filepath.IsLocal(relative) || e != nil || !bytes.Equal(b, data) {
		t.Fatal("incorrect owner copy", e)
	}

}
func TestNativeProjectTreeCrossVolume(t *testing.T) {
	f, _, _ := treeStationSetup(t, false, true)
	x := recycleTurn(t, f, "station", "cross-volume")
	folder := stationTreeFolder(t, x, "cross")
	directoryPage(t, x, recycleArgs{"path": "cross", "recursive": false}, "same_volume_required")
	req := recycleInput("cross", controlSHA(nil), "")
	req["parameters"].(recycleArgs)["directory"] = recycleArgs{"entries": 1, "recursive": false}
	recycleReceipt(t, x, req, "same_volume_required")
	if st, e := os.Stat(folder); e != nil || !st.IsDir() {
		t.Fatal(e)
	}
}

func TestNativeProjectTreeInterrupted(t *testing.T) {
	f, dir, marker := treeStationSetup(t, true, false)
	turn := func(trace string) *localToolSet { return recycleTurn(t, f, "station", trace) }
	x := turn("setup")
	name := "待核对"
	folder := stationTreeFolder(t, x, name)
	file := filepath.Join(folder, "child")
	data := []byte("synthetic")
	if e := os.WriteFile(file, data, 0600); e != nil {
		t.Fatal(e)
	}
	page := directoryPage(t, x, recycleArgs{"path": name, "recursive": true}, "completed")
	var deleted string
	for _, phase := range []string{"prepared", "delete", "restore"} {
		point, restore := "tree_moved", ""
		if phase == "prepared" {
			point = phase
		}
		if phase == "restore" {
			restore = deleted
		}
		if e := os.WriteFile(marker, []byte(point), 0600); e != nil {
			t.Fatal(e)
		}
		task := turn("crash-" + phase)
		denyDirectoryCall(t, task, nativeChangeName, directoryInput(page, restore))
		if e := os.Remove(marker); e != nil {
			t.Fatal(e)
		}
		id := task.run.Operations[0].Target
		if phase == "delete" {
			deleted = id
			f = localRestartChat(t, f)
			f.handler.chat.projectTools.options.CatalogDirectory = dir
		}
		lookup := recycleArgs{"task_id": id}
		recycleReceipt(t, turn("lookup-"+phase), lookup, "in_progress_or_unknown")
		recoverReq := recycleArgs{"task_id": id, "action": "recover"}
		blocked := turn("revoke-" + phase)
		checks := 0
		blocked.modelGuard = func(ctx context.Context) error {
			checks++
			if checks >= 2 {
				return errDirectoryDenied
			}
			return ctx.Err()
		}
		denyDirectoryCall(t, blocked, nativeTaskName, recoverReq)
		if checks < 2 {
			t.Fatal("missing final challenge", phase)
		}
		recycleReceipt(t, turn("pending-"+phase), lookup, "in_progress_or_unknown")
		if phase == "prepared" {
			raced := turn("race")
			checks = 0
			raced.modelGuard = func(ctx context.Context) error {
				checks++
				if checks == 2 {
					return os.WriteFile(file, []byte("modified"), 0600)
				}
				return ctx.Err()
			}
			recycleReceipt(t, raced, recoverReq, "in_progress_or_unknown")
			if b, e := os.ReadFile(file); e != nil || string(b) != "modified" {
				t.Fatal("missing concurrent edit", e)
			}
			if e := os.WriteFile(file, data, 0600); e != nil {
				t.Fatal(e)
			}
		}
		want := "completed"
		if phase == "prepared" {
			want = "not_deleted"
		}
		result := recycleReceipt(t, turn("recover-"+phase), recoverReq, want)
		recycleReceipt(t, turn("repeat-"+phase), recoverReq, want)
		if phase != "prepared" && len(result.Manifest) != 2 {
			t.Fatal(result)
		}
		if phase == "delete" {
			if _, e := os.Stat(folder); !os.IsNotExist(e) {
				t.Fatal("unexpected source", e)
			}
		} else if b, e := os.ReadFile(file); e != nil || !bytes.Equal(b, data) {
			t.Fatal(phase, e)
		}
	}
}

func TestNativeProjectTreeModel(t *testing.T) {
	f, _, _ := treeStationSetup(t, false, false)
	x := recycleTurn(t, f, "station", "setup")
	name := "model"
	folder := stationTreeFolder(t, x, name)
	params := recycleArgs{"path": name, "recursive": false}
	page := directoryPage(t, x, params, "completed")
	digest := page.Result.(recycleArgs)["expected_sha256"].(string)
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
				return localToolCall(nativeQueryName, directoryQuery(params)), nil
			case 3:
				if !strings.Contains(localModelHistory(turns), digest) {
					return "", errors.New("missing preview")
				}
				return localToolCall("discover_tools", recycleArgs{"query": nativeChangeName}), nil
			case 4:
				if !hasTool(tools, nativeChangeName) {
					return "", errors.New("missing change")
				}
				return localToolCall(nativeChangeName, directoryInput(page, "")), nil
			case 5:
				if _, e := os.Stat(folder); !os.IsNotExist(e) {
					return "", errors.New("folder present")
				}
				rows, e := x.projectOrigins(ctx, "", 0, 1)
				if e != nil || len(rows) != 1 || !strings.Contains(localModelHistory(turns), rows[0].Target) {
					return "", errors.New("no verified task reference")
				}
				return localToolCall(nativeChangeName, directoryInput(page, rows[0].Target)), nil
			case 6:
				return `{"action":"reply","messages":["已核对测试目录"],"reason":"synthetic"}`, nil
			}
			return "", errors.New("unexpected repeat")
		}}, nil
	}
	code, out := localChatSend(f, "model-directory", "用项目开发工具预览测试目录，可恢复删除再原位恢复")
	if code != 200 || calls != 6 {
		t.Fatal(code, calls, out)
	}
	if s, e := os.Stat(folder); e != nil || !s.IsDir() {
		t.Fatal("folder not restored", e)
	}
}
