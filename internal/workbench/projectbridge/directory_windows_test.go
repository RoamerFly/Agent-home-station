package projectbridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbenchlink"
)

func TestDirectoryRights(t *testing.T) {
	g := Chat{Rights: Rights{ID: "current", Ops: []string{"read", "list", "copy_directory", "delete_file"}}}
	if !g.Allows("server_copy_preview") || g.Allows("server_delete_preview") || g.Allows("server_restore") {
		t.Fatal("wrong previews")
	}
	for _, tool := range g.Tools() {
		if !json.Valid(tool.InputSchema) || !workbenchlink.IsProjectTool(tool.Name) {
			t.Fatal(tool.Name)
		}
		if tool.Name == "server_copy" && !strings.Contains(string(tool.InputSchema), `"enum":[false]`) {
			t.Fatal("recursive included")
		}
		if tool.Name == "server_delete" && strings.Contains(string(tool.InputSchema), `"directory"`) {
			t.Fatal("directory deletion offered")
		}
	}
}

func TestProjectDirectoryRoundTrip(t *testing.T) {
	tools := os.Getenv("AHS_TEST_PROJECT_TOOLS")
	if tools == "" {
		t.Skip("requires project tool preview")
	}
	p, catalog, e := Discover(tools)
	if e != nil {
		t.Fatal(e)
	}
	ctx := t.Context()
	dir := t.TempDir()
	root := filepath.Join(dir, "project")
	for _, folder := range []string{"source/sub", "target"} {
		if err := os.MkdirAll(filepath.Join(root, folder), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "source/sub/demo.txt"), []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
	g := Chat{Rights: Rights{ID: strings.Repeat("d", 64), Ops: []string{"list", "read", "copy_directory", "move_directory", "rename_directory", "delete_directory", "restore_directory", "recursive"}}, Program: p, State: filepath.Join(dir, "tasks")}
	if e := p.Validate(dir, tools, root, g.Ops, catalog); e != nil {
		t.Fatal(e)
	}
	owner := projecttask.Access{Caller: "local-owner", State: g.State}
	a := g.Access("bilibili")
	if e := owner.Change("work", root, g.Ops, false); e != nil {
		t.Fatal(e)
	}
	if e := a.Change("work", "", g.Ops, false); e != nil {
		t.Fatal(e)
	}
	if g.Authorization, e = WorkVersion(ctx, a); e != nil {
		t.Fatal(e)
	}
	n := 0
	check := func(context.Context) error { return nil }
	log := func(tooltask.Request, *tooltask.Receipt) error { return nil }
	type params = map[string]any
	run := func(op string, args params) params {
		t.Helper()
		n++
		data, _ := json.Marshal(args)
		raw, err := g.Invoke(ctx, a.Caller, tools, catalog, "turn", n, op, data, check, log)
		var result params
		if err != nil || json.Unmarshal([]byte(raw), &result) != nil || result["state"] != "completed" {
			t.Fatalf("%s %v %s", op, err, raw)
		}
		return result
	}
	if _, err := g.Invoke(ctx, a.Caller, tools, catalog, "bad", 0, "server_copy", json.RawMessage(`{"source":"source/sub/demo.txt","path":"copy.txt"}`), check, func(tooltask.Request, *tooltask.Receipt) error {
		t.Fatal("directory-only grant reached file write")
		return nil
	}); err == nil {
		t.Fatal("unexpected file permission")
	}
	for _, step := range [][3]string{{"server_copy", "source", "copy"}, {"server_rename", "copy", "renamed"}, {"server_move", "renamed", "target/moved"}} {
		preview := run("server_copy_preview", params{"path": step[1], "recursive": true})["result"].(map[string]any)
		run(step[0], params{"path": step[2], "source": step[1], "resource_version": preview["resource_version"], "expected_sha256": preview["expected_sha256"], "directory": preview["directory"]})
	}
	const path = "target/moved"
	preview := run("server_delete_preview", params{"path": path, "recursive": true})["result"].(map[string]any)
	change := params{"path": path, "directory": preview["directory"], "expected_sha256": preview["expected_sha256"]}
	removed := run("server_delete", change)
	if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
		t.Fatal("not recycled")
	}
	change["restore_id"] = removed["task_id"]
	run("server_restore", change)
	for _, folder := range []string{"source", path} {
		if out, err := os.ReadFile(filepath.Join(root, folder, "sub", "demo.txt")); err != nil || string(out) != "contents" {
			t.Fatal("missing nested file", err)
		}
	}
}
