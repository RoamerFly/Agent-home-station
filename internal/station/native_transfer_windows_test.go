package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/projecttask"
)

func TestNativeProjectTransfer(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_NATIVE_PREVIEW_ROOT to a project tool build")
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(root, "publictools")
	row := localProjectToolByID(t, f, projecttask.ID)
	data, _ := json.Marshal(row["native_project"])
	var v projectReview
	if json.Unmarshal(data, &v) != nil || v.Candidate == nil || !v.Candidate.CanTransfer {
		t.Fatal(row)
	}
	d := projectDecision{Action: "approve", Review: v.Review, Targets: []string{"station", "bilibili", "douyin"}, Writes: map[string][]string{
		"station":  {"server_copy", "server_move", "server_rename", "copy_directory", "move_directory", "rename_directory", "recursive"},
		"bilibili": {"server_write"}, "douyin": {"copy_directory"},
	}}
	if code, out := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, out)
	}
	x := recycleTurn(t, f, "station", "transfer")
	bili := recycleTurn(t, f, "bilibili", "create")
	dy := recycleTurn(t, f, "douyin", "empty")
	query := func(op string, p recycleArgs) recycleArgs {
		t.Helper()
		raw := localWorkspaceToolCall(t, x, nativeQueryName, recycleArgs{"operation": op, "parameters": p})
		var q projecttask.QueryReply
		if json.Unmarshal([]byte(raw), &q) != nil || q.State != "completed" {
			t.Fatal(raw)
		}
		return q.Result.(recycleArgs)
	}
	blob := []byte("sample")
	original := recycleFile(t, x, "source.txt", blob)
	folder := stationTreeFolder(t, x, "folder")
	file := func(op, src, dst string) recycleArgs {
		t.Helper()
		read := query("server_read", recycleArgs{"path": src, "length": 0, "include_sha256": true})
		return recycleArgs{"operation": op, "parameters": recycleArgs{"path": dst, "source": src, "expected_sha256": read["file_sha256"], "resource_version": read["resource_version"]}}
	}
	first := file("server_copy", "source.txt", "other.txt")
	for _, other := range []*localToolSet{bili, dy} {
		denyDirectoryCall(t, other, nativeChangeName, first)
	}
	denyDirectoryCall(t, x, nativeChangeName, recycleArgs{"operation": "server_write", "parameters": recycleArgs{"path": "other.txt", "content": "invalid"}})
	denyDirectoryCall(t, dy, nativeQueryName, recycleArgs{"operation": "server_copy_preview", "parameters": recycleArgs{"path": "folder", "recursive": true}})
	r := recycleReceipt(t, x, first, "completed")
	recycleReceipt(t, x, recycleArgs{"task_id": r.TaskID}, "completed")
	recycleReceipt(t, x, file("server_rename", "other.txt", "renamed.txt"), "completed")
	recycleReceipt(t, x, file("server_move", "renamed.txt", "folder/moved.txt"), "completed")
	tree := func(op, src, dst string) {
		t.Helper()
		page := query("server_copy_preview", recycleArgs{"path": src, "recursive": true})
		p := recycleArgs{"path": dst}
		for _, key := range []string{"source", "directory", "resource_version", "expected_sha256"} {
			p[key] = page[key]
		}
		recycleReceipt(t, x, recycleArgs{"operation": op, "parameters": p}, "completed")
	}
	tree("server_copy", "folder", "duplicate")
	tree("server_rename", "duplicate", "renamed")
	tree("server_move", "renamed", "folder/sub")
	for _, path := range []string{original, filepath.Join(folder, "moved.txt"), filepath.Join(folder, "sub", "moved.txt")} {
		if data, err := os.ReadFile(path); err != nil || string(data) != string(blob) {
			t.Fatal(path, err)
		}
	}
}
