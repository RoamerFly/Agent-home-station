package station

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"wechat-bot/internal/pluginhost"
)

func installStatusFixture(t *testing.T, f *localHomeFixture, dir string) (*localProjectToolHost, pluginhost.InstalledPackage) {
	t.Helper()
	ctx := t.Context()
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	host, err := f.handler.chat.projectTools.forFish(record.FishID)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := host.store.Prepare(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	item, err := host.store.Install(ctx, prepared.Token, prepared.Digest, prepared.Package.Permissions)
	if err != nil {
		t.Fatal(err)
	}
	return host, item
}

func TestHostComponentPreflight(t *testing.T) {
	f, home := localAppInstallFixture(t)
	f.handler.chat.projectTools.options.CatalogDirectory = t.TempDir()
	ctx := t.Context()
	install := func(id string) {
		t.Helper()
		host, item := installStatusFixture(t, f, filepath.Join("..", "..", "plugins", id))
		if got := localProjectToolByID(t, f, id); got["business_state"] != "disabled" || got["enabled"] != false {
			t.Fatal(got)
		}
		if _, err := host.store.SetEnabled(ctx, id, item.Revision, true); err != nil {
			t.Fatal(err)
		}
	}
	install("speech")
	if got := localProjectToolByID(t, f, "speech"); got["business_state"] != "migration_pending" || got["declared_capabilities"] != nil || got["pending_capabilities"] == nil {
		t.Fatal(got)
	}
	const id = "project-development"
	install(id)
	view := localProjectToolByID(t, f, id)
	if view["authorized"] != true || view["dependencies_ready"] != true || view["declared_capabilities"] == nil || view["installed_transport"] != "mcp-stdio" {
		t.Fatal(view)
	}
	if code, _ := f.request("POST", "/api/local/home", map[string]any{"action": "pause", "revision": home["revision"]}, true); code != 200 {
		t.Fatal(code)
	}
	if got := localProjectToolByID(t, f, id); got["authorized"] != false || got["business_state"] != "permission_missing" || got["installed"] != true {
		t.Fatal(got)
	}
}

func TestHostComponentMissingDependency(t *testing.T) {
	f, _ := localAppInstallFixture(t)
	f.handler.chat.projectTools.options.CatalogDirectory = t.TempDir()
	dir := filepath.Join(t.TempDir(), "fixture")
	if err := os.CopyFS(dir, os.DirFS("../../plugins/project-development")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plugin.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var pkg map[string]any
	if err = json.Unmarshal(raw, &pkg); err != nil {
		t.Fatal(err)
	}
	pkg["id"] = "fixture-tool"
	pkg["dependencies"] = []map[string]string{{"id": "missing-tool", "version": "^1.0.0"}}
	raw, err = json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	host, item := installStatusFixture(t, f, dir)
	if _, err = host.store.SetEnabled(t.Context(), item.Package.ID, item.Revision, true); err != nil {
		t.Fatal(err)
	}
	got := localProjectToolByID(t, f, item.Package.ID)
	if got["business_state"] != "dependencies_unavailable" || got["dependencies_ready"] != false || got["dependency_issue"] != "dependency_missing" || got["dependency_id"] != "missing-tool" {
		t.Fatal(got)
	}
}

func TestNativeProjectWriteCompatibility(t *testing.T) {
	p := discoveredToolPackage{}
	p.ID = "project-development"
	p.Permissions = []string{"workspace.read", "workspace.write"}
	p.Runtime.Transport, p.Runtime.Entrypoint = "native-cli", "Tool.exe"
	v := &nativeComponentStatus{Verified: true, DependenciesReady: true, Version: "0.1.15", Capabilities: append(slices.Clone(projectQueries), "server_mkdir", "server_write", "server_edit")}
	check := func(want bool) {
		t.Helper()
		candidate := projectCandidate(p, v)
		if candidate == nil || candidate.CanWrite != want {
			t.Fatalf("candidate %v, want write %v", candidate, want)
		}
	}
	check(false)
	v.Version = "0.1.16"
	check(true)
	legacy := slices.Clone(v.Capabilities)
	v.Capabilities = append(v.Capabilities, "server_delete", "server_restore")
	v.Version = "0.1.17"
	if c := projectCandidate(p, v); !c.CanWrite || c.permits("server_delete") || c.permits("server_restore") {
		t.Fatal("old version got extra permissions")
	}
	v.Version = "0.1.18"
	if c := projectCandidate(p, v); !c.permits("server_delete") || !c.permits("server_restore") {
		t.Fatal("missing recycle support")
	}
	if c := projectCandidate(p, v); c.permits("delete_directory") || c.permits("restore_directory") || c.permits("recursive") || stationRight(v.Version, "server_delete") != "delete" {
		t.Fatal("old approval widened")
	}
	v.Version = "0.1.19"
	if c := projectCandidate(p, v); c.permits("delete_directory") || stationRight(v.Version, "server_delete") != "delete_file" {
		t.Fatal("missing preview declaration")
	}
	v.Capabilities = append(v.Capabilities, "server_delete_preview")
	if c := projectCandidate(p, v); !c.permits("delete_directory") || !c.permits("restore_directory") || !c.permits("recursive") {
		t.Fatal("missing tree grant")
	}
	if projectCandidate(p, v).permits("permanent_file") {
		t.Fatal("old tool widened")
	}
	v.Version = "0.1.20"
	if c := projectCandidate(p, v); !c.permits("permanent_file") || !c.permits("permanent_directory") || !c.permits("permanent_recursive") {
		t.Fatal("missing purge rights")
	}
	v.Capabilities = v.Capabilities[:len(v.Capabilities)-2]
	if projectCandidate(p, v).CanPurge {
		t.Fatal("missing purge preview")
	}
	if c := projectCandidate(p, v); !c.permits("server_delete") || c.permits("server_restore") || c.permits("restore_directory") {
		t.Fatal("restore missing from manifest")
	}
	v.Capabilities = legacy
	check(true)
	p.Permissions = p.Permissions[:1]
	check(false)
	p.Permissions = p.Permissions[:2]
	v.Capabilities = v.Capabilities[:len(v.Capabilities)-1]
	check(false)
}

func TestNativeComponentCatalog(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_NATIVE_PREVIEW_ROOT to a clean four-component Windows preview build")
	}
	f, home := localAppInstallFixture(t)
	const tool = "project-development"
	apps, tools := t.TempDir(), t.TempDir()
	f.handler.home.appCatalog = apps
	f.handler.home.toolPackages = tools
	f.handler.chat.projectTools.options.CatalogDirectory = tools
	if got := localProjectToolByID(t, f, tool); got["catalog_state"] != "missing" {
		t.Fatal(got)
	}
	copyPackage := func(source, dest string) {
		t.Helper()
		if err := os.CopyFS(dest, os.DirFS(source)); err != nil {
			t.Fatal(err)
		}
	}
	ids := []string{"wechat", "bilibili", "douyin"}
	for _, id := range ids {
		copyPackage(filepath.Join(root, "applications", id), filepath.Join(apps, id))
	}
	toolDir := filepath.Join(tools, "移动后的工具")
	copyPackage(filepath.Join(root, "publictools", tool), toolDir)
	check := func(row map[string]any, op string) {
		t.Helper()
		v, ok := row["native"].(map[string]any)
		if !ok || row["catalog_state"] != "standalone" || v["verified"] != true || v["station_authorized"] != false || v["dependencies_ready"] != true {
			t.Fatal(row)
		}
		caps, ok := v["capabilities"].([]any)
		expected := []any{op}
		version, _ := v["version"].(string)
		previewPatch := func(minor int) int {
			var patch int
			if _, err := fmt.Sscanf(version, fmt.Sprintf("0.%d.%%d", minor), &patch); err == nil && version == fmt.Sprintf("0.%d.%d", minor, patch) && patch >= 0 {
				return patch
			}
			return -1
		}
		if row["id"] == "bilibili" && previewPatch(2) >= 0 {
			expected = append(expected, "bilibili.comments")
		}
		if patch := previewPatch(1); row["id"] == tool && patch >= 1 {
			expected = append(expected, "server_status", "server_list", "server_read")
			if patch >= 2 {
				expected = append(expected, "server_search")
				if patch >= 7 {
					expected = append(expected, "server_delete_preview")
				}
				if patch >= 10 {
					expected = append(expected, "server_copy_preview")
				}
			}
			if patch >= 3 {
				expected = append(expected, "server_mkdir", "server_write", "server_edit")
			}
			if patch >= 6 {
				expected = append(expected, "server_delete", "server_restore")
			}
			if patch >= 9 {
				expected = append(expected, "server_copy")
			}
			if patch >= 13 {
				expected = append(expected, "server_rename", "server_move")
			}
			if patch >= 15 {
				expected = append(expected, "server_windows_process", "server_process_read")
			}
		}
		if !ok || !slices.Equal(caps, expected) {
			t.Fatal(row)
		}
	}
	checkApps := func(broken string) {
		t.Helper()
		code, out := f.request("GET", "/api/local/apps/catalog", nil, false)
		if code != 200 {
			t.Fatal(code)
		}
		rows := out["applications"].([]any)
		if len(rows) != 3 {
			t.Fatal(rows)
		}
		for _, r := range rows {
			row := r.(map[string]any)
			if row["install_state"] != "not_installed" || row["source_available"] != false || row["connected"] == true {
				t.Fatal(row)
			}
			if row["id"] == "wechat" && broken != "" {
				if row["catalog_state"] != broken {
					t.Fatal(row)
				}
			} else {
				check(row, "tools.list")
			}
		}
	}
	checkApps("")
	view := localProjectToolByID(t, f, tool)
	check(view, "project.digest")
	code, agentView := f.request("GET", "/api/local/project-tools?view=agent", nil, false)
	if code != 200 {
		t.Fatal(code)
	}
	found := false
	for _, item := range agentView["tools"].([]any) {
		row := item.(map[string]any)
		if row["id"] == tool {
			check(row, "project.digest")
			found = true
		}
	}
	if !found {
		t.Fatal("standalone capability absent from agent status")
	}
	if view["installed"] != false || view["catalog_available"] != false || view["runtime_ready"] != false || view["business_state"] != "standalone_only" {
		t.Fatal(view)
	}
	if code, _ := f.request("PUT", "/api/local/project-tools/"+tool, map[string]any{"action": "install", "approve_artifacts": true}, true); code != 409 {
		t.Fatal(code)
	}
	if code, _ := f.request("POST", "/api/local/apps/wechat/install", map[string]any{"digest": localCatalogApplication(t, f)["digest"], "revision": home["revision"]}, true); code != 409 {
		t.Fatal(code)
	}
	host, item := installStatusFixture(t, f, "../../plugins/project-development")
	assertRetained := func(want string) {
		t.Helper()
		got := localProjectToolByID(t, f, tool)
		if got["catalog_state"] != want || got["installed_version"] != item.Package.Version || got["enabled"] != false || got["update_available"] != false {
			t.Fatal(got)
		}
		after, err := host.store.Installed(t.Context(), tool)
		if err != nil || after.Digest != item.Digest || after.Revision != item.Revision || !slices.Equal(after.Permissions, item.Permissions) {
			t.Fatal("host copy changed", err)
		}
	}
	assertRetained("standalone")
	if code, _ := f.request("PUT", "/api/local/project-tools/"+tool, map[string]any{"action": "upgrade", "approve_artifacts": true, "revision": item.Revision}, true); code != 409 {
		t.Fatal(code)
	}
	for _, path := range []string{filepath.Join(toolDir, "Tool.exe"), filepath.Join(apps, "wechat", "WeChat.exe")} {
		if err := os.Rename(path, path+".away"); err != nil {
			t.Fatal(err)
		}
	}
	assertRetained("invalid")
	checkApps("invalid")
	copyPackage(filepath.Join(root, "applications", "wechat"), filepath.Join(apps, "other"))
	copyPackage(filepath.Join(root, "publictools", tool), filepath.Join(tools, "other"))
	assertRetained("duplicate")
	checkApps("duplicate")
}
