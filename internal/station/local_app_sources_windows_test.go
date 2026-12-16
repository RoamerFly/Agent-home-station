package station

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	appcatalog "wechat-bot/connected-apps"
	"wechat-bot/internal/pluginhost"
)

func appSourceFixture(t *testing.T, f *localHomeFixture, ids ...string) string {
	t.Helper()
	catalog := t.TempDir()
	for _, id := range ids {
		dir := filepath.Join(catalog, id)
		if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "connected-apps", id))); err != nil {
			t.Fatal(err)
		}
	}
	f.handler.SetApplicationPackagesDirectory(catalog)
	return catalog
}

func appSourceConsent(t *testing.T, f *localHomeFixture, id, scope string, checkout bool) localSourceGrant {
	t.Helper()
	code, out := f.request("GET", "/api/local/apps/catalog", nil, false)
	if code != 200 {
		t.Fatal(code, out)
	}
	for _, entry := range out["applications"].([]any) {
		row := entry.(map[string]any)
		if row["id"] == id {
			binding, _ := row["source_binding"].(string)
			if binding == "" || row["source_available"] != true {
				t.Fatal("no verified source", row)
			}
			return localSourceGrant{AppID: id, Scope: scope, Digest: row["digest"].(string), Binding: binding, Checkout: checkout}
		}
	}
	t.Fatal("missing app", id)
	return localSourceGrant{}
}

func TestApplicationSourceCreatorGrants(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	catalog := appSourceFixture(t, f, "bilibili", "douyin")
	g := appSourceConsent(t, f, "bilibili", "bilibili", true)
	dy := appSourceConsent(t, f, "douyin", "douyin", false)
	original := filepath.Join(catalog, "bilibili", "adapter", "entry.json")
	before := creatorDirectoryTools(t, f, "bilibili", "before-grant")
	denyDirectoryCall(t, before, "server_read", map[string]any{"path": original})
	bad := g
	bad.Scope = "douyin"
	setSources(t, f, 409, bad)
	bad = g
	bad.Binding = strings.Repeat("a", 64)
	setSources(t, f, 409, bad)
	setSources(t, f, 200, g, dy)
	denyDirectoryCall(t, before, "server_read", map[string]any{"path": original})
	main := noticeToolSet(t, f, "not-shared", true)
	denyDirectoryCall(t, main, "server_read", map[string]any{"path": original})
	a, b := creatorDirectoryTools(t, f, "bilibili", "create-app-copy"), creatorDirectoryTools(t, f, "douyin", "read-dy")
	all, err := a.List(t.Context())
	if err != nil || !hasTool(all, localAppCheckoutName) || hasTool(all, localCheckoutName) {
		t.Fatal("checkout discovery", err)
	}
	for _, row := range directoryStatus(t, a, map[string]any{}).Directories {
		if row.AppID != "" && row.AppID != "bilibili" {
			t.Fatal(row)
		}
	}
	root := sourceDir(t, a, "application_package")
	adapter := sourceDir(t, a, "application_adapter")
	if root.AppID != "bilibili" || root.Digest != g.Digest || root.EntryPoint != "adapter/entry.json" || root.CapabilitiesFile != "capabilities.json" || adapter.Parent != root.ID || !slices.Contains(root.Operations, "checkout") {
		t.Fatal(root, adapter)
	}
	sourceDir(t, b, "application_adapter")
	if v := localWorkspaceToolCall(t, b, "server_read", map[string]string{"path": filepath.Join(catalog, "douyin", "capabilities.json")}); !strings.Contains(v, "observation.web-page-text") {
		t.Fatal("missing capabilities", v)
	}
	denyDirectoryCall(t, b, "server_read", map[string]any{"path": original})
	denyDirectoryCall(t, b, localAppCheckoutName, map[string]string{"app_id": "douyin", "package_digest": dy.Digest})
	denyDirectoryCall(t, a, "server_write", map[string]string{"path": filepath.Join(root.Path, "added.txt"), "content": "blocked"})
	denyDirectoryCall(t, a, localCheckoutName, map[string]string{"plugin_id": "bilibili", "package_digest": g.Digest})
	args := map[string]string{"app_id": "bilibili", "package_digest": g.Digest}
	out := localWorkspaceToolCall(t, a, localAppCheckoutName, args)
	if !strings.Contains(out, `"state":"created"`) {
		t.Fatal(out)
	}
	copy := sourceDir(t, a, "application_checkout")
	if !strings.Contains(copy.Path, filepath.Join("Workbenches", "bilibili", "projects", "app-sources")) {
		t.Fatal(copy)
	}
	if _, err := pluginhost.VerifyDescriptor(copy.Path, "app.json"); err != nil {
		t.Fatal(err)
	}
	denyDirectoryCall(t, b, "server_list", map[string]string{"path": copy.Path})
	localWorkspaceToolCall(t, a, "server_write", map[string]string{"path": filepath.Join(copy.Path, "编辑记录.txt"), "content": "workbench edit"})
	other := creatorDirectoryTools(t, f, "bilibili", "reopen-copy")
	if out = localWorkspaceToolCall(t, other, localAppCheckoutName, args); !strings.Contains(out, `"existing"`) {
		t.Fatal(out)
	}
	if out = localWorkspaceToolCall(t, other, "server_read", map[string]string{"path": filepath.Join(copy.Path, "编辑记录.txt")}); !strings.Contains(out, "workbench edit") {
		t.Fatal(out)
	}
	if _, err := pluginhost.VerifyDescriptor(root.Path, "app.json"); err != nil {
		t.Fatal("original modified", err)
	}
	if out = localWorkspaceToolCall(t, a, localAppCheckoutName, args); !strings.Contains(out, "previous_result") {
		t.Fatal(out)
	}
	first := directoryStatus(t, a, map[string]any{"limit": 1})
	app := f.handler.home.biliWorkbench.app
	power, err := app.Power()
	if err != nil {
		t.Fatal(err)
	}
	power, err = app.SetPower(power.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	if a.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("pause ignored")
	}
	if _, err = app.SetPower(power.Revision, true); err != nil {
		t.Fatal(err)
	}
	if a.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("old source evidence revived")
	}
	next := creatorDirectoryTools(t, f, "bilibili", "after-pause")
	denyDirectoryCall(t, next, "server_status", map[string]string{"cursor": first.Next})
	denyDirectoryCall(t, next, "server_read", map[string]string{"path": original})
	if out = localWorkspaceToolCall(t, next, "server_read", map[string]string{"path": filepath.Join(copy.Path, "编辑记录.txt")}); !strings.Contains(out, "workbench edit") {
		t.Fatal("lost working copy")
	}
}

func TestApplicationSourceOwnerCopyAndRegistration(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili")
	catalog := appSourceFixture(t, f, "bilibili", "douyin")
	g := appSourceConsent(t, f, "bilibili", "main", true)
	missing, _ := appcatalog.Lookup("douyin")
	setSources(t, f, 409, localSourceGrant{AppID: "douyin", Scope: "main", Digest: missing.Digest, Binding: g.Binding})
	setSources(t, f, 200, g)
	_, home := f.request("GET", "/api/local/home", nil, false)
	code, installed := f.request("POST", "/api/local/apps/bilibili/install", map[string]any{"digest": g.Digest, "revision": home["revision"]}, true)
	if code != 200 {
		t.Fatal(code, installed)
	}
	legacy := installed["directory"].(string)
	marker := filepath.Join(legacy, "owner.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	tools := noticeToolSet(t, f, "main-copy", true)
	old := sourceDir(t, tools, "owner_app_checkout")
	if old.Path != legacy || old.AppID != "bilibili" {
		t.Fatal(old)
	}
	localWorkspaceToolCall(t, tools, localAppCheckoutName, map[string]string{"app_id": "bilibili", "package_digest": g.Digest})
	if sourceDir(t, tools, "application_checkout").Path == legacy {
		t.Fatal("overlaid existing copy")
	}
	a := creatorDirectoryTools(t, f, "bilibili", "own-workspace")
	for _, d := range directoryStatus(t, a, map[string]any{}).Directories {
		if d.AppID != "" {
			t.Fatal(d)
		}
	}
	denyDirectoryCall(t, a, "server_read", map[string]string{"path": marker})
	if err := os.WriteFile(filepath.Join(catalog, "bilibili", "adapter", "entry.json"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if tools.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("source changed but evidence remained valid")
	}
	fresh := noticeToolSet(t, f, "stale-main", true)
	denyDirectoryCall(t, fresh, localAppCheckoutName, map[string]string{"app_id": "bilibili", "package_digest": g.Digest})
	if data, err := os.ReadFile(marker); err != nil || string(data) != "keep" {
		t.Fatal("lost prior edits", err)
	}
}

func TestApplicationSourceWechatExcludesRuntime(t *testing.T) {
	x := newSurfShareFixture(t)
	catalog := appSourceFixture(t, x.f, "wechat")
	dir := filepath.Join(catalog, "wechat")
	for _, path := range []string{"runtime/windows-x64/private.txt", "adapter/__pycache__/private.txt"} {
		name := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("synthetic-private-sentinel"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	g := appSourceConsent(t, x.f, "wechat", "main", true)
	setSources(t, x.f, 200, g)
	tools := noticeToolSet(t, x.f, "wechat-package", true)
	if d := sourceDir(t, tools, "application_package"); d.AppID != "wechat" {
		t.Fatal(d)
	}
	for _, sub := range []string{"runtime", "adapter"} {
		out := localWorkspaceToolCall(t, tools, "server_list", map[string]string{"path": filepath.Join(dir, sub)})
		if strings.Contains(out, "windows-x64") || strings.Contains(out, "__pycache__") {
			t.Fatal("hidden paths leaked", out)
		}
	}
	denyDirectoryCall(t, tools, "server_read", map[string]string{"path": filepath.Join(dir, "runtime", "windows-x64", "private.txt")})
	denyDirectoryCall(t, tools, "server_list", map[string]string{"path": filepath.Join(dir, "adapter", "__pycache__")})
	out := localWorkspaceToolCall(t, tools, "server_search", map[string]any{"path": dir, "content": "synthetic-private-sentinel", "exclude_dirs": []string{}})
	if strings.Contains(out, "private.txt") {
		t.Fatal("hidden contents leaked", out)
	}
	localWorkspaceToolCall(t, tools, localAppCheckoutName, map[string]string{"app_id": "wechat", "package_digest": g.Digest})
	d := sourceDir(t, tools, "application_checkout")
	if _, err := os.Stat(filepath.Join(d.Path, "runtime", "windows-x64")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if x.sends != nil {
		t.Fatal("unexpected platform operation")
	}
}

func TestApplicationSourceDestinationJunction(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili")
	appSourceFixture(t, f, "bilibili")
	g := appSourceConsent(t, f, "bilibili", "main", true)
	setSources(t, f, 200, g)
	tools := noticeToolSet(t, f, "junction-app", true)
	home := directoryStatus(t, tools, map[string]any{}).Directories[0].Path
	outside := t.TempDir()
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(home, "projects", "app-sources"), outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	args, _ := json.Marshal(map[string]string{"app_id": g.AppID, "package_digest": g.Digest})
	if out, err := tools.Call(t.Context(), localAppCheckoutName, args); err == nil || out != "" {
		t.Fatal("junction accepted")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestApplicationSourcePauseDuringCheckout(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili")
	appSourceFixture(t, f, "bilibili")
	g := appSourceConsent(t, f, "bilibili", "main", true)
	setSources(t, f, 200, g)
	tools := noticeToolSet(t, f, "pause-during-copy", true)
	grant, err := tools.fileGrant(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(grant.Directory, "projects", "app-sources")
	raw, _ := json.Marshal(map[string]string{"app_id": g.AppID, "package_digest": g.Digest})
	app := f.handler.home.biliWorkbench.app
	state, err := app.Power()
	if err != nil {
		t.Fatal(err)
	}
	checkCheckoutRevocation(t, tools, parent, localAppCheckoutName, raw, &tools.access.home.appInstallMu, func() {
		if _, err := app.SetPower(state.Revision, false); err != nil {
			t.Fatal(err)
		}
	})
}
