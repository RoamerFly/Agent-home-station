package station

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projectplugin"
)

func TestWechatProjectInstalledWorkspace(t *testing.T) {
	testWechatProjectInstalled(t, false, nil)
}

func TestWechatProjectSources(t *testing.T) {
	testWechatProjectInstalled(t, true, nil)
}

func TestWechatIndependentProject(t *testing.T) {
	testWechatProjectInstalled(t, false, testWechatFiles)
}

func TestWechatProjectDocument(t *testing.T) {
	testWechatProjectInstalled(t, false, testWechatDocument)
}

type wechatProjectCase func(*testing.T, *localHomeFixture, *stationAttachmentTools, func(string, string, string, time.Time) companion.Input, companion.Input)

func testWechatProjectInstalled(t *testing.T, sources bool, exercise wechatProjectCase) {
	independent := exercise != nil
	if !independent && os.Getenv("AHS_LOCAL_PROJECT_TOOL_RUNTIME_ROOT") == "" {
		t.Skip("Windows isolated project runtime required")
	}
	f := localChatFixture(t)
	ctx := t.Context()
	chat := f.handler.chat
	if independent {
		root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
		if root == "" {
			t.Skip("use the Windows project tool preview")
		}
		chat.projectTools.options.CatalogDirectory = filepath.Join(root, "publictools")
	} else {
		chat.projectTools.options = localProjectToolWindowsOptionsFor(t, projectplugin.ID)
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(t.TempDir(), "native-token")
	if err := os.WriteFile(key, []byte("synthetic-token"), 0600); err != nil {
		t.Fatal(err)
	}
	native, err := linuxnative.New(linuxnative.Config{URL: "http://127.0.0.1:1", TokenFile: key, Account: "synthetic-account"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	before := now.Add(-time.Minute)
	const owner, room = "person-one", "fixture-room@chatroom"
	worker := &stationWechatWorker{dir: t.TempDir(), connectionID: wechatapp.ConnectionID(native.Account())}
	binding := stationWechatOwnerState{Account: native.Account(), Revision: 1, Binding: &stationWechatOwnerBinding{Sender: owner, Dataset: "synthetic", Message: "binding", Fish: record.FishID, Owner: record.LocalOwner.ID, BoundAt: before}}
	if err := worker.saveWechatOwner(binding); err != nil {
		t.Fatal(err)
	}
	memory, err := companion.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer memory.Close()
	blocked := false
	allowed := map[string]time.Time{owner: before, room: before}
	scope := &wechatProjectScope{worker: worker, grants: chat.grants, reply: allowed, write: map[string]time.Time{owner: before}}
	a := &stationAttachmentTools{native: native, projects: chat.projectTools, store: memory, blocked: func() bool { return blocked }, crossConnection: worker.connectionID, projectScope: scope}
	trace := func(thread, sender, id string, stamp time.Time) companion.Input {
		when := stamp.Format(time.RFC3339Nano)
		in := companion.Input{Channel: "wechat", Account: native.Account(), Thread: thread, Sender: sender, Text: "合成项目请求", TraceID: id, MessageTime: when, Mode: "direct", Directed: true, IsGroup: thread == room,
			Source: &companion.SourceRef{InstanceID: memory.SourceInstanceID(), Account: native.Account(), Thread: thread, Sender: sender, MessageID: id, OccurredAt: when}}
		if err := memory.Observe(in, localConversationConfig(""), now); err != nil {
			t.Fatal(err)
		}
		return in
	}
	original := trace(owner, owner, "local-msg", now)
	a.SetTrace(original)
	denied := func(name, args string) {
		t.Helper()
		if v, err := a.Call(ctx, name, json.RawMessage(args)); err == nil {
			t.Fatalf("accepted %s %s: %s", name, args, v)
		}
	}
	denied("server_status", "{}")
	scope.read = allowed
	denied("server_status", "{}")
	if independent {
		exercise(t, f, a, trace, original)
		return
	}
	route := "/api/local/project-tools/" + projectplugin.ID
	view := localProjectToolByID(t, f, projectplugin.ID)
	if view["installed"] != true {
		if code, out := f.request("PUT", route, map[string]any{"action": "install", "approve_artifacts": true, "package_digest": view["package_digest"]}, true); code != 200 {
			t.Fatal(code, out)
		}
		view = localProjectToolByID(t, f, projectplugin.ID)
	}
	denied("server_status", "{}")
	if code, out := f.request("PUT", route, map[string]any{"action": "enable", "revision": localProjectToolRevision(t, view)}, true); code != 200 {
		t.Fatal(code, out)
	}
	host, err := chat.projectTools.forFish(record.FishID)
	if err != nil {
		t.Fatal(err)
	}
	enabled, err := host.store.Installed(ctx, projectplugin.ID)
	if err != nil {
		t.Fatal(err)
	}
	listed := func(name string) bool {
		t.Helper()
		tools, err := a.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range tools {
			if wechatProjectPermission(row.Name) == "" {
				continue
			}
			if strings.Contains(row.Description+string(row.InputSchema), "fish_home") || strings.Contains(string(row.InputSchema), `"global"`) {
				t.Fatal("private or ungranted scope advertised", row.Name)
			}
		}
		return slices.ContainsFunc(tools, func(row mcptools.Tool) bool { return row.Name == name })
	}
	if !listed("server_write") || listed("server_exec") {
		t.Fatal("effective workspace tools missing or overbroad")
	}
	call := func(name, args string) string {
		t.Helper()
		v, err := a.Call(ctx, name, json.RawMessage(args))
		if err != nil {
			t.Fatal(name, err)
		}
		return v
	}
	status := func(args string) agenthost.DirectoryPage {
		t.Helper()
		var page agenthost.DirectoryPage
		if err := json.Unmarshal([]byte(call("server_status", args)), &page); err != nil || len(page.Directories) == 0 {
			t.Fatal(page, err)
		}
		return page
	}
	if sources {
		// The policy snapshot used by this synthetic run is also the one
		// consulted by the owner's settings endpoint.
		worker.policy.Grants, worker.policy.ProjectReadGrants, worker.policy.ProjectWriteGrants = scope.reply, scope.read, scope.write
		previous := chat.wechat
		chat.wechat = &stationWechat{workers: map[string]*stationWechatWorker{worker.connectionID: worker}}
		defer func() { chat.wechat = previous }()
		code, targets := f.request("GET", "/api/local/tool-grants/wechat", nil, false)
		if code != 200 {
			t.Fatal(code, targets)
		}
		rows := targets["targets"].([]any)
		if len(rows) != 2 {
			t.Fatal(rows)
		}
		grant := localSourceGrant{PluginID: projectplugin.ID, Scope: "wechat", Revision: enabled.Revision, Digest: enabled.Digest, Checkout: true}
		group := grant
		for _, v := range rows {
			row := v.(map[string]any)
			if row["thread"] == owner {
				grant.Binding = row["source_binding"].(string)
			} else if row["thread"] == room {
				group.Binding = row["source_binding"].(string)
			}
		}
		if grant.Binding == group.Binding || grant.Binding == "" || group.Binding == "" {
			t.Fatal("no isolated bindings")
		}
		setSources(t, f, 409, group)
		group.Checkout = false
		wrong := grant
		wrong.Binding = localCheckpointKey("other-account")
		setSources(t, f, 409, wrong)
		main := grant
		main.Scope, main.Binding = "main", ""
		setSources(t, f, 200, main)
		dir, err := host.store.PackageDirectory(grant.Digest)
		if err != nil {
			t.Fatal(err)
		}
		source := filepath.Join(dir, "plugin.json")
		read, _ := json.Marshal(map[string]string{"path": source})
		args, _ := json.Marshal(map[string]string{"plugin_id": grant.PluginID, "package_digest": grant.Digest})
		if listed(localCheckoutName) {
			t.Fatal("main consent inherited")
		}
		denied("server_read", string(read))
		denied(localCheckoutName, string(args))
		grant.Since = before.Format(time.RFC3339Nano)
		setSources(t, f, 200, grant)
		a.SetTrace(original)
		if listed(localCheckoutName) {
			t.Fatal("old message acquired new permission")
		}
		denied("server_read", string(read))
		a.SetTrace(trace(room, owner, "other-thread", time.Now().UTC()))
		denied("server_read", string(read))
		a.SetTrace(trace(owner, owner, "copy-interrupted", time.Now().UTC()))
		page := status("{}")
		parent := filepath.Join(page.Directories[0].Path, "projects", "tool-sources")
		checkCheckoutRevocation(t, a, parent, localCheckoutName, args, &chat.projectTools.update, func() { setSources(t, f, 200) })
		setSources(t, f, 200, grant, group)
		a.SetTrace(trace(room, "other-member", "other-group-message", time.Now().UTC()))
		denied("server_read", string(read))
		a.SetTrace(trace(room, owner, "group-read", time.Now().UTC()))
		if listed(localCheckoutName) || !strings.Contains(call("server_read", string(read)), projectplugin.ID) {
			t.Fatal("group read")
		}
		denied(localCheckoutName, string(args))
		fresh := trace(owner, owner, "copy-authorized", time.Now().UTC())
		a.SetTrace(fresh)
		if !listed(localCheckoutName) || !a.EphemeralToolResult(localCheckoutName) {
			t.Fatal("missing host checkout or retry guard")
		}
		a.crossConnection = "other"
		denied(localCheckoutName, string(args))
		a.crossConnection = worker.connectionID
		var installed agenthost.Directory
		for _, d := range status("{}").Directories {
			if d.Source == "installed_tool" {
				installed = d
			}
		}
		if installed.Digest != grant.Digest || installed.Path != dir || !slices.Contains(installed.Operations, "checkout") || slices.Contains(installed.Operations, "write") {
			t.Fatal(installed)
		}
		if !strings.Contains(call("server_read", string(read)), projectplugin.ID) {
			t.Fatal("source not read")
		}
		list, _ := json.Marshal(map[string]string{"path": dir})
		if !strings.Contains(call("server_list", string(list)), "plugin.json") {
			t.Fatal("source not listed")
		}
		search, _ := json.Marshal(map[string]any{"path": source, "content": projectplugin.ID, "limit": 1})
		if !strings.Contains(call("server_search", string(search)), "plugin.json") {
			t.Fatal("source not found")
		}
		write, _ := json.Marshal(map[string]string{"path": filepath.Join(dir, "must-not-create"), "content": "unauthorized"})
		denied("server_write", string(write))
		denied(localCheckoutName, `{"plugin_id":"project-development","package_digest":"wrong"}`)
		if out := call(localCheckoutName, string(args)); !strings.Contains(out, `"created"`) {
			t.Fatal(out)
		}
		var copyPath string
		for _, d := range status("{}").Directories {
			if d.Source == "tool_checkout" {
				copyPath = d.Path
			}
		}
		if filepath.Dir(copyPath) != parent {
			t.Fatal(copyPath)
		}
		marker := filepath.Join(copyPath, "marker.txt")
		write, _ = json.Marshal(map[string]string{"path": marker, "content": "preserved"})
		call("server_write", string(write))
		if out := call(localCheckoutName, string(args)); !strings.Contains(out, `"existing"`) {
			t.Fatal(out)
		}
		stamp := a.MemoryResultAuthorization()
		if !a.MemoryResultAuthorized(stamp) {
			t.Fatal("missing evidence")
		}
		setSources(t, f, 200)
		if a.MemoryResultAuthorized(stamp) || a.ValidateGenerationSources(ctx) == nil {
			t.Fatal("revoked evidence")
		}
		a.SetTrace(fresh)
		denied("server_read", string(read))
		readMarker, _ := json.Marshal(map[string]string{"path": marker})
		if !strings.Contains(call("server_read", string(readMarker)), "preserved") {
			t.Fatal("working copy lost")
		}
		a.SetTrace(trace(room, owner, "group-denied", time.Now().UTC()))
		denied("server_read", string(readMarker))
		scope.account = map[string]time.Time{owner: before}
		setSources(t, f, 200, grant)
		a.SetTrace(trace(owner, owner, "global-request", time.Now().UTC()))
		global, _ := json.Marshal(map[string]any{"path": source, "global": true})
		denied("server_read", string(global))
		for _, d := range status(`{"global":true}`).Directories {
			if d.Source != "wechat_account" {
				t.Fatal(d)
			}
		}
		binding.Revision++
		if err := worker.saveWechatOwner(binding); err != nil {
			t.Fatal(err)
		}
		a.SetTrace(trace(owner, owner, "rebound-request", time.Now().UTC()))
		denied("server_read", string(read))
		return
	}
	page := status(`{"limit":1}`)
	next := `{"cursor":"` + page.Next + `"}`
	if page.Next == "" || status(next).Directories[0].Parent != page.Directories[0].ID {
		t.Fatal(page)
	}
	denied("server_status", `{"global":true}`)
	denied("server_read", `{"fish_home":true,"path":"a"}`)
	write := `{"path":"projects/synthetic.txt","content":"original"}`
	result := call("server_write", write)
	if result != call("server_write", write) {
		t.Fatal("write did not reuse verified receipt")
	}
	file := filepath.Join(page.Directories[0].Path, "projects", "synthetic.txt")
	read, _ := json.Marshal(map[string]string{"path": file})
	if !strings.Contains(call("server_read", string(read)), "original") {
		t.Fatal("file not read")
	}
	edit, _ := json.Marshal(map[string]string{"path": file, "old_text": "original", "new_text": "changed", "expected_sha256": externalDigest([]byte("original"))})
	call("server_edit", string(edit))
	if !strings.Contains(call("server_list", `{"path":"projects"}`), "synthetic.txt") || !strings.Contains(call("server_search", `{"path":"projects","content":"changed"}`), "synthetic.txt") {
		t.Fatal("missing edited file")
	}
	a.SetTrace(trace(room, owner, "group-msg", now))
	if listed("server_write") || !listed("server_read") {
		t.Fatal("incorrect group permissions")
	}
	denied("server_write", write)
	denied("server_read", string(read))
	denied("server_status", next)
	denied("server_status", `{"global":true}`)
	if status("{}").Directories[0].Path == page.Directories[0].Path {
		t.Fatal("shared thread root")
	}
	a.SetTrace(trace(room, "other", "unbound", now))
	denied("server_status", "{}")
	a.SetTrace(trace(owner, owner, "old", before.Add(-time.Hour)))
	a.trace.MessageTime = original.MessageTime
	denied("server_status", "{}")
	a.SetTrace(original)
	a.crossConnection = "other"
	denied("server_status", "{}")
	a.crossConnection = worker.connectionID
	scope.account = map[string]time.Time{owner: before}
	denied("server_status", next)
	if global := status(`{"global":true}`); slices.Contains(global.Directories[0].Operations, "write") {
		t.Fatal(global)
	}
	denied("server_write", `{"path":"global.txt","content":"bad","global":true}`)
	globalRead, _ := json.Marshal(map[string]any{"global": true, "path": file})
	if !strings.Contains(call("server_read", string(globalRead)), "changed") {
		t.Fatal("global read failed")
	}
	merged := &publicToolAccess{primary: a, public: &publicToolAccessFixture{}}
	stamp := merged.MemoryResultAuthorization()
	delivery := merged.ForkTools().(*publicToolAccess)
	delivery.SetTrace(original)
	if stamp == "" || !delivery.MemoryResultAuthorized(stamp) || !merged.EphemeralToolResult("server_read") {
		t.Fatal("missing delivery or retry guard")
	}
	guard := func() {
		t.Helper()
		if merged.ValidateGenerationSources(context.Background()) == nil || delivery.MemoryResultAuthorized(stamp) {
			t.Fatal("revoked result still valid")
		}
	}
	binding.Revision++
	binding.Binding = nil
	if err := worker.saveWechatOwner(binding); err != nil {
		t.Fatal(err)
	}
	guard()
	binding.Revision++
	binding.Binding = &stationWechatOwnerBinding{Sender: owner, Dataset: "synthetic", Message: "binding", Fish: record.FishID, Owner: record.LocalOwner.ID, BoundAt: before}
	if err := worker.saveWechatOwner(binding); err != nil {
		t.Fatal(err)
	}
	guard()
	a.SetTrace(original)
	status("{}")
	stamp = merged.MemoryResultAuthorization()
	blocked = true
	guard()
	blocked = false
	grants := chat.grants.View()
	grants.Files = false
	grants, err = chat.grants.Save(grants)
	if err != nil {
		t.Fatal(err)
	}
	guard()
	denied("server_write", write)
	grants.Files = true
	if _, err = chat.grants.Save(grants); err != nil {
		t.Fatal(err)
	}
	guard()
	a.SetTrace(original)
	status("{}")
	if _, err = host.store.SetEnabled(ctx, projectplugin.ID, enabled.Revision, false); err != nil {
		t.Fatal(err)
	}
	guard()
}
