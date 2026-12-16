package admin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/pluginhost"
)

func TestProjectSourceOwnerAndGroup(t *testing.T) {
	f, p := trustedAgent(t)
	store := installProjectPluginTestRuntime(t, p)
	item, err := store.Installed(t.Context(), projectPluginID)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := store.PackageDirectory(item.Digest)
	if err != nil {
		t.Fatal(err)
	}
	page := readProjectDirectories(t, p, map[string]any{})
	page.expect(t, "installed_tool", dir, "list", "read", "search", "checkout")
	cfg, err := p.hostConfig()
	if err != nil || slices.Contains(cfg.Isolation.ReadOnly, dir) || slices.Contains(cfg.Roots, dir) {
		t.Fatal("source became a process mount", err)
	}
	file := filepath.Join(dir, "plugin.json")
	read := map[string]any{"path": file}
	if !strings.Contains(accountTool(t, p, "server_read", read), projectPluginID) {
		t.Fatal("no manifest")
	}
	if !strings.Contains(accountTool(t, p, "server_list", map[string]any{"path": dir}), "plugin.json") {
		t.Fatal("no source listing")
	}
	if !strings.Contains(accountTool(t, p, "server_search", map[string]any{"path": file, "content": projectPluginID}), "plugin.json") {
		t.Fatal("no source match")
	}
	deniedAccountTool(t, p, "server_write", map[string]any{"path": filepath.Join(dir, "extra.txt"), "content": "blocked"})
	if _, err := os.Stat(filepath.Join(dir, "extra.txt")); !os.IsNotExist(err) {
		t.Fatal("source was modified", err)
	}
	deniedAccountTool(t, p, "server_read", map[string]any{"path": file, "global": true})
	deniedAccountTool(t, p, "project_checkout_plugin", map[string]any{"plugin_id": projectPluginID, "package_digest": strings.Repeat("0", 64)})
	args := map[string]any{"plugin_id": projectPluginID, "package_digest": item.Digest}
	copyPath := func() string {
		t.Helper()
		var result struct{ Path string }
		if err := json.Unmarshal([]byte(accountTool(t, p, "project_checkout_plugin", args)), &result); err != nil {
			t.Fatal(err)
		}
		page := readProjectDirectories(t, p, map[string]any{})
		page.expect(t, "tool_checkout", result.Path, "list", "read", "search", "write", "edit")
		return result.Path
	}
	owner := copyPath()
	f.manager.mu.Lock()
	f.manager.config.GroupRules = append(f.manager.config.GroupRules, GroupRule{ID: "creative@chatroom"})
	f.manager.mu.Unlock()
	trace := p.trace
	trace.IsGroup, trace.Thread, trace.Sender, trace.TraceID = true, "creative@chatroom", "member", "group-inline"
	p.SetTrace(trace)
	deniedAccountTool(t, p, "server_read", read)
	deniedAccountTool(t, p, "server_list", map[string]any{"path": owner})
	group := copyPath()
	if owner == group {
		t.Fatal("shared workspace")
	}
	if slices.ContainsFunc(readProjectDirectories(t, p, map[string]any{}).Directories, func(d agenthost.Directory) bool { return d.Source == "installed_tool" || d.Path == owner }) {
		t.Fatal("private installation or owner copy disclosed to group")
	}
	trace.Account = "another-account"
	p.SetTrace(trace)
	deniedAccountTool(t, p, "project_checkout_plugin", args)
}

func TestProjectSourceRevocation(t *testing.T) {
	_, p := trustedAgent(t)
	store := installProjectPluginTestRuntime(t, p)
	ctx := t.Context()
	ready, err := store.Prepare(ctx, "../../templates/plugins/python-stdio")
	if err != nil {
		t.Fatal(err)
	}
	echo, err := store.Install(ctx, ready.Token, ready.Digest, ready.Package.Permissions)
	if err != nil {
		t.Fatal(err)
	}
	id := echo.Package.ID
	args := map[string]any{"plugin_id": id, "package_digest": echo.Digest}
	deniedAccountTool(t, p, "project_checkout_plugin", args)
	if _, err := store.SaveConfiguration(ctx, id, pluginhost.ConfigUpdate{Values: map[string]json.RawMessage{}}); err != nil {
		t.Fatal(err)
	}
	echo, err = store.SetEnabled(ctx, id, echo.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := store.PackageDirectory(echo.Digest)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Path string }
	if err := json.Unmarshal([]byte(accountTool(t, p, "project_checkout_plugin", args)), &result); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(result.Path, "edit.txt")
	if err := os.WriteFile(marker, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	first := readProjectDirectories(t, p, map[string]any{"limit": 1})
	file := filepath.Join(dir, "plugin.json")
	raw, _ := json.Marshal(map[string]string{"path": file})
	policy, job, cap := projectPolicyJob(t, p, "server_read", raw)
	if err := policy.Check(ctx, job, cap); err != nil || len(policy.sources) != 1 {
		t.Fatal("missing pinned source", err)
	}
	echo, err = store.SetEnabled(ctx, id, echo.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Check(ctx, job, cap); err == nil {
		t.Fatal("stale read authorized")
	}
	deniedAccountTool(t, p, "project_checkout_plugin", args)
	deniedAccountTool(t, p, projectReviewPluginName, map[string]any{"plugin_id": id, "digest": echo.Digest})
	deniedAccountTool(t, p, "server_read", map[string]any{"path": file})
	if !strings.Contains(accountTool(t, p, "server_read", map[string]any{"path": marker}), "retained") {
		t.Fatal("lost edited copy")
	}
	if _, err := store.SetEnabled(ctx, id, echo.Revision, true); err != nil {
		t.Fatal(err)
	}
	if err := policy.Check(ctx, job, cap); err == nil {
		t.Fatal("read revived")
	}
	deniedAccountTool(t, p, "server_status", map[string]any{"cursor": first.Next})
}
