package projectbridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbenchlink"
)

func TestDisabledExternalDirectory(t *testing.T) {
	tools := t.TempDir()
	parent := t.TempDir()
	program := filepath.Join(parent, "offline")
	root, err := os.OpenRoot(tools)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := componentrefs.Edit(root, func(entries componentrefs.Entries) error {
		entries["external-tools"] = componentrefs.Entry{Directory: program, Disabled: true, Manifest: strings.Repeat("a", 64)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	catalog, err := pluginhost.DiscoverTools(tools)
	if err != nil {
		t.Fatal(err)
	}
	if SeparatePackages(parent, catalog) || SeparatePackages(filepath.Join(program, "data"), catalog) || !SeparatePackages(filepath.Join(parent, "other"), catalog) {
		t.Fatal("offline directory protection")
	}
}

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

func TestCopyChatRejectsStagingOverrides(t *testing.T) {
	g := Chat{Rights: Rights{ID: "grant", Ops: []string{"read"}}}
	if g.Allows("server_copy_step") {
		t.Fatal("read permission allowed copy control")
	}
	for _, raw := range []string{`{"transfer":{"id":"foreign"}}`, `{"batch":{"id":"foreign"}}`, `{"page_bytes":1}`, `{"page_entries":1}`, `{"total_bytes":2,"page_bytes":0}`, `{"directory":{},"page_entries":1,"page_bytes":1}`} {
		if _, err := g.copyParams(t.Context(), "wechat", "chat-test", "server_copy", json.RawMessage(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	if _, err := g.copyParams(t.Context(), "wechat", "chat-test", "server_copy_step", json.RawMessage(`{"task_id":"chat-test","action":"continue_copy","path":"other"}`)); err == nil {
		t.Fatal("changed path")
	}
}

func TestChatUploadRejectsOverrides(t *testing.T) {
	g := Chat{Rights: Rights{ID: "test", Ops: []string{"read"}}}
	if g.Allows("server_upload_step") {
		t.Fatal("read-only access")
	}
	for _, raw := range []string{`{"path":"x","content":"text","upload":{"id":"foreign"}}`, `{"path":"x","content":"text","total_bytes":10}`, `{"path":"x","content":"text","offset":5}`} {
		if _, _, err := g.uploadParams(t.Context(), "wechat", "chat-new", "server_write", json.RawMessage(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	if _, _, err := g.uploadParams(t.Context(), "wechat", "chat-new", "server_upload_step", json.RawMessage(`{"action":"append","task_id":"chat-old","content":"a","path":"other"}`)); err == nil {
		t.Fatal("path override")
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
	g := Chat{Rights: Rights{ID: strings.Repeat("d", 64), Ops: []string{"list", "read", "create", "edit", "copy_directory", "move_directory", "rename_directory", "delete_directory", "restore_directory", "recursive"}}, Program: p, State: filepath.Join(dir, "tasks")}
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
	call := func(op string, args params, want string) params {
		t.Helper()
		n++
		data, _ := json.Marshal(args)
		raw, err := g.Invoke(ctx, a.Caller, tools, catalog, "turn", n, op, data, check, log)
		var result params
		if err != nil || json.Unmarshal([]byte(raw), &result) != nil || result["state"] != want {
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
	run := func(op string, args params) params { return call(op, args, "completed") }
	digest := func(v string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(v))) }
	file := filepath.Join(root, "draft.txt")
	firstWrite := call("server_write", params{"path": "draft.txt", "content": "甲", "total_bytes": 6, "payload_sha256": digest("甲乙")}, "partial")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("published incomplete file")
	}
	// Reopen the tool and reconstruct the grant without retaining a live session.
	saved, _ := json.Marshal(g)
	g = Chat{}
	if err := json.Unmarshal(saved, &g); err != nil {
		t.Fatal(err)
	}
	checked := call("server_upload_step", params{"task_id": firstWrite["task_id"], "action": "probe"}, "partial")
	run("server_upload_step", params{"task_id": checked["task_id"], "action": "append", "content": "乙"})
	edit := params{"path": "draft.txt", "expected_sha256": digest("甲乙"), "offset": 3, "length": 3, "content": "ab", "total_bytes": 4, "payload_sha256": digest("abcd")}
	stopped := call("server_edit", edit, "partial")
	call("server_upload_step", params{"task_id": stopped["task_id"], "action": "abort"}, "cancelled")
	if got, err := os.ReadFile(file); err != nil || string(got) != "甲乙" {
		t.Fatal("changed after cancel", err)
	}
	secondWrite := call("server_edit", edit, "partial")
	run("server_upload_step", params{"task_id": secondWrite["task_id"], "action": "append", "encoding": "base64", "content": "Y2Q="})
	if got, err := os.ReadFile(file); err != nil || string(got) != "甲abcd" {
		t.Fatal("wrong edit", string(got), err)
	}
	pre := run("server_copy_preview", params{"path": "source", "recursive": true})["result"].(params)
	start := params{"path": "split", "source": "source", "directory": pre["directory"], "resource_version": pre["resource_version"], "expected_sha256": pre["expected_sha256"], "page_entries": 1}
	first := call("server_copy", start, "partial")
	if _, err := os.Stat(filepath.Join(root, "split")); !os.IsNotExist(err) {
		t.Fatal("partial copy published")
	}
	for _, caller := range []string{"wechat", "douyin"} {
		raw, _ := json.Marshal(params{"task_id": first["task_id"], "action": "continue_copy"})
		if _, e := g.Invoke(ctx, caller, tools, catalog, "wrong-app", 1, "server_copy_step", raw, check, log); e == nil {
			t.Fatal("cross-app continuation", caller)
		}
		if _, e := g.Tasks(ctx, caller, json.RawMessage(`{}`), nil, nil, check); e == nil {
			t.Fatal("cross-app inventory", caller)
		}
	}
	call("server_copy_step", params{"task_id": first["task_id"], "action": "probe_copy"}, "partial")
	call("server_copy_step", params{"task_id": first["task_id"], "action": "abort_copy"}, "cancelled")
	if _, err := os.Stat(filepath.Join(root, "split")); !os.IsNotExist(err) {
		t.Fatal("cancelled copy published")
	}
	next := call("server_copy", start, "partial")
	run("server_copy_step", params{"task_id": next["task_id"], "action": "continue_copy", "page_entries": 5})
	if data, err := os.ReadFile(filepath.Join(root, "split/sub/demo.txt")); err != nil || string(data) != "contents" {
		t.Fatal("bad copy", err)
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

func TestResourceJunction(t *testing.T) {
	project, other := t.TempDir(), t.TempDir()
	link := filepath.Join(other, "linked")
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, project)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, output)
	}
	if SeparateDirectory(project, filepath.Join(link, "new", "config.json")) || SeparateDirectory(link, filepath.Join(project, "model")) {
		t.Fatal("junction accepted")
	}
}
