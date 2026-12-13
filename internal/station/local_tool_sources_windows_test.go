package station

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
)

func sourceFixture(t *testing.T, f *localHomeFixture) (localSourceGrant, string) {
	t.Helper()
	f.handler.chat.projectTools.options.CatalogDirectory = t.TempDir()
	host, item := installStatusFixture(t, f, "../../plugins/project-development")
	enabled, err := host.store.SetEnabled(t.Context(), item.Package.ID, item.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	view := localProjectToolByID(t, f, item.Package.ID)
	if view["installed_digest"] != item.Digest || view["enabled"] != true {
		t.Fatal(view)
	}
	dir, err := host.store.PackageDirectory(item.Digest)
	if err != nil {
		t.Fatal(err)
	}
	return localSourceGrant{Scope: "main", PluginID: item.Package.ID, Digest: item.Digest, Revision: enabled.Revision, Checkout: true}, dir
}

func setSources(t *testing.T, f *localHomeFixture, want int, grants ...localSourceGrant) {
	t.Helper()
	policy := f.handler.chat.grants.View()
	policy.Sources = grants
	if code, out := f.request("PUT", "/api/local/tool-grants", policy, true); code != want {
		t.Fatal(code, out)
	}
}

func sourceDir(t *testing.T, tools *localToolSet, kind string) agenthost.Directory {
	t.Helper()
	page := directoryStatus(t, tools, map[string]any{})
	for _, dir := range page.Directories {
		if dir.Source == kind {
			return dir
		}
	}
	t.Fatal("missing source", kind, page)
	return agenthost.Directory{}
}

func TestLocalToolSourceCheckoutAndRecovery(t *testing.T) {
	f := localChatFixture(t)
	g, dir := sourceFixture(t, f)
	in := map[string]string{"plugin_id": g.PluginID, "package_digest": g.Digest}
	original := filepath.Join(dir, "runtime", "main.py")
	read := map[string]string{"path": original}
	denied := noticeToolSet(t, f, "no-source", true)
	denyDirectoryCall(t, denied, "server_read", read)
	denyDirectoryCall(t, denied, localCheckoutName, in)
	bad := g
	bad.Digest = strings.Repeat("0", 64)
	setSources(t, f, 409, bad)
	setSources(t, f, 409, g, g)
	setSources(t, f, 200, g)
	denyDirectoryCall(t, denied, "server_read", read)
	tools := noticeToolSet(t, f, "copy-source", true)
	all, err := tools.List(t.Context())
	if err != nil || !hasTool(all, localCheckoutName) {
		t.Fatal("checkout not offered", err)
	}
	root := sourceDir(t, tools, "installed_tool")
	if root.Path != dir || root.PluginID != g.PluginID || root.Digest != g.Digest || !slices.Equal(root.Operations, []string{"list", "read", "search", "checkout"}) {
		t.Fatal(root)
	}
	if !strings.Contains(localWorkspaceToolCall(t, tools, "server_list", map[string]string{"path": dir}), "runtime") {
		t.Fatal("no source listing")
	}
	if !strings.Contains(localWorkspaceToolCall(t, tools, "server_search", map[string]string{"path": dir, "content": "class Wire"}), "main.py") {
		t.Fatal("no source match")
	}
	if !strings.Contains(localWorkspaceToolCall(t, tools, "server_read", read), "class Wire") {
		t.Fatal("missing source contents")
	}
	denyDirectoryCall(t, tools, "server_write", map[string]string{"path": filepath.Join(dir, "new.txt"), "content": "no"})
	denyDirectoryCall(t, tools, "server_edit", map[string]string{"path": original, "old_text": "class Wire", "new_text": "class Changed"})
	denyDirectoryCall(t, tools, "server_list", map[string]string{"path": filepath.Dir(dir)})
	denyDirectoryCall(t, tools, localCheckoutName, map[string]string{"plugin_id": g.PluginID, "package_digest": bad.Digest})
	out := localWorkspaceToolCall(t, tools, localCheckoutName, in)
	var result struct {
		Path, State string
		Files       int
		Bytes       int64
	}
	if json.Unmarshal([]byte(out), &result) != nil || result.State != "created" || result.Files < 3 || result.Bytes <= 0 {
		t.Fatal(out)
	}
	if out = localWorkspaceToolCall(t, tools, localCheckoutName, in); !strings.Contains(out, `"recovered":true`) || !strings.Contains(out, `"recorded"`) {
		t.Fatal(out)
	}
	copy := sourceDir(t, tools, "tool_checkout")
	if copy.Path != result.Path || !slices.Contains(copy.Operations, "edit") {
		t.Fatal(copy)
	}
	contents, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	edited := filepath.Join(result.Path, "runtime", "main.py")
	localWorkspaceToolCall(t, tools, "server_edit", map[string]string{"path": edited, "expected_sha256": externalDigest(contents), "old_text": "class Wire", "new_text": "class EditedWire"})
	f = localRestartChat(t, f)
	recovered := noticeToolSet(t, f, "copy-source", false)
	if out = localWorkspaceToolCall(t, recovered, localCheckoutName, in); !strings.Contains(out, `"recorded"`) {
		t.Fatal(out)
	}
	fresh := noticeToolSet(t, f, "second-source", true)
	if d := sourceDir(t, fresh, "tool_checkout"); d.Path != result.Path {
		t.Fatal(d)
	}
	if out = localWorkspaceToolCall(t, fresh, localCheckoutName, in); !strings.Contains(out, `"existing"`) {
		t.Fatal(out)
	}
	if out = localWorkspaceToolCall(t, fresh, "server_read", map[string]string{"path": edited}); !strings.Contains(out, "EditedWire") {
		t.Fatal("edits lost")
	}
	if b, err := os.ReadFile(original); err != nil || string(b) != string(contents) {
		t.Fatal("installed copy changed", err)
	}
	first := directoryStatus(t, fresh, map[string]any{"limit": 1})
	setSources(t, f, 200)
	if fresh.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("grant withdrawal accepted stale evidence")
	}
	denyDirectoryCall(t, fresh, localCheckoutName, in)
	next := noticeToolSet(t, f, "withdraw", true)
	denyDirectoryCall(t, next, "server_read", read)
	denyDirectoryCall(t, next, "server_status", map[string]string{"cursor": first.Next})
	if out = localWorkspaceToolCall(t, next, "server_read", map[string]string{"path": edited}); !strings.Contains(out, "EditedWire") {
		t.Fatal("lost owned file")
	}
}

func TestLocalToolSourceCreatorScopeAndIntegrity(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	g, dir := sourceFixture(t, f)
	g.Scope = "bilibili"
	readOnly := g
	readOnly.Scope = "douyin"
	readOnly.Checkout = false
	setSources(t, f, 200, g, readOnly)
	in := map[string]string{"plugin_id": g.PluginID, "package_digest": g.Digest}
	main := noticeToolSet(t, f, "main-closed", true)
	denyDirectoryCall(t, main, "server_list", map[string]string{"path": dir})
	a, b := creatorDirectoryTools(t, f, "bilibili", "b-source"), creatorDirectoryTools(t, f, "douyin", "d-source")
	if !slices.Contains(sourceDir(t, a, "installed_tool").Operations, "checkout") || slices.Contains(sourceDir(t, b, "installed_tool").Operations, "checkout") {
		t.Fatal("wrong effective scope")
	}
	denyDirectoryCall(t, b, localCheckoutName, in)
	localWorkspaceToolCall(t, a, localCheckoutName, in)
	dest := sourceDir(t, a, "tool_checkout")
	if !strings.Contains(dest.Path, filepath.Join("Workbenches", "bilibili")) {
		t.Fatal(dest)
	}
	denyDirectoryCall(t, b, "server_list", map[string]string{"path": dest.Path})
	extra := filepath.Join(dir, "__pycache__")
	if err := os.Mkdir(extra, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extra, "private.txt"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("unindexed cache accepted")
	}
	c := creatorDirectoryTools(t, f, "bilibili", "bad-source")
	denyDirectoryCall(t, c, "server_search", map[string]string{"path": dir, "content": "synthetic"})
	denyDirectoryCall(t, c, localCheckoutName, in)
	for _, row := range directoryStatus(t, c, map[string]any{}).Directories {
		if row.PluginID != "" {
			t.Fatal("invalid installation exposed", row)
		}
	}
}

func TestLocalToolSourceDisableInvalidatesRevision(t *testing.T) {
	f := localChatFixture(t)
	g, dir := sourceFixture(t, f)
	setSources(t, f, 200, g)
	a := noticeToolSet(t, f, "old-source", true)
	page := directoryStatus(t, a, map[string]any{"limit": 2})
	host := a.projectTools.host
	off, err := host.store.SetEnabled(t.Context(), g.PluginID, g.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	if a.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("disabled source still valid")
	}
	if _, err = host.store.SetEnabled(t.Context(), g.PluginID, off.Revision, true); err != nil {
		t.Fatal(err)
	}
	b := noticeToolSet(t, f, "new-source", true)
	denyDirectoryCall(t, b, "server_status", map[string]string{"cursor": page.Next})
	denyDirectoryCall(t, b, "server_list", map[string]string{"path": dir})
	setSources(t, f, 200)
}

func TestLocalToolSourceScriptedChat(t *testing.T) {
	f := localChatFixture(t)
	g, _ := sourceFixture(t, f)
	setSources(t, f, 200, g)
	calls := 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(_ context.Context, _ string, turns []map[string]string) (string, error) {
			calls++
			history := localModelHistory(turns)
			switch calls {
			case 1:
				return localToolCall("server_status", map[string]int{"limit": 32}), nil
			case 2:
				if !strings.Contains(history, g.Digest) || !strings.Contains(history, "installed_tool") {
					t.Error("installed package missing from tool response")
				}
				return localToolCall(localCheckoutName, map[string]string{"plugin_id": g.PluginID, "package_digest": g.Digest}), nil
			case 3:
				if !strings.Contains(history, "created") || !strings.Contains(history, "tool-sources") {
					t.Error("checkout receipt missing")
				}
				return localToolCall("server_read", map[string]string{"path": "projects/tool-sources/" + g.PluginID + "-" + g.Digest + "/runtime/main.py"}), nil
			default:
				if !strings.Contains(history, "class Wire") {
					t.Error("copied source not returned")
				}
				return `{"action":"reply","messages":["已创建开发副本并读到入口文件。"]}`, nil
			}
		}), nil
	}
	if code, out := localChatSend(f, "checkout-chat", "请复制项目开发工具并检查副本入口"); code != 200 || out["status"] != "completed" || calls < 4 {
		t.Fatalf("chat failed %d %v %d", code, out, calls)
	}
}

func TestLocalToolSourceInFlightRevocation(t *testing.T) {
	f := localChatFixture(t)
	g, _ := sourceFixture(t, f)
	setSources(t, f, 200, g)
	tools := noticeToolSet(t, f, "during-checkout", true)
	grant, err := tools.fileGrant(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(grant.Directory, "projects", "tool-sources")
	raw, _ := json.Marshal(map[string]string{"plugin_id": g.PluginID, "package_digest": g.Digest})
	checkCheckoutRevocation(t, tools, parent, localCheckoutName, raw, &tools.projectTools.update, func() {
		setSources(t, f, 200)
	})
}

func checkCheckoutRevocation(t *testing.T, tools interface {
	Call(context.Context, string, json.RawMessage) (string, error)
}, parent, name string, raw json.RawMessage, lock sync.Locker, revoke func()) {
	t.Helper()
	// Hold the same update lock as the installer until the stage exists.
	lock.Lock()
	locked := true
	defer func() {
		if locked {
			lock.Unlock()
		}
	}()
	done := make(chan error, 1)
	go func() { _, err := tools.Call(t.Context(), name, raw); done <- err }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, _ := os.ReadDir(parent)
		if len(list) > 0 && strings.HasPrefix(list[0].Name(), ".checkout-") {
			break
		}
		select {
		case err := <-done:
			t.Fatal("checkout ended before publish lock", err)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("checkout was not staged")
		}
	}
	revoke()
	lock.Unlock()
	locked = false
	if err := <-done; err == nil {
		t.Fatal("published after revocation")
	}
	if list, err := os.ReadDir(parent); err != nil || len(list) != 0 {
		t.Fatal("stale stage or published copy", list, err)
	}
}

func TestLocalToolSourceJunctionDestination(t *testing.T) {
	f := localChatFixture(t)
	g, _ := sourceFixture(t, f)
	setSources(t, f, 200, g)
	tools := noticeToolSet(t, f, "junction-copy", true)
	grant, err := tools.fileGrant(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	mount := filepath.Join(grant.Directory, "projects", "tool-sources")
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", mount, outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	denyDirectoryCall(t, tools, localCheckoutName, map[string]string{"plugin_id": g.PluginID, "package_digest": g.Digest})
	if list, err := os.ReadDir(outside); err != nil || len(list) != 0 {
		t.Fatal("junction received files", list, err)
	}
}
