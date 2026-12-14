package station

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

func testWechatFiles(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, original companion.Input) {
	ctx := t.Context()
	settings := func() projectReview {
		t.Helper()
		row := localProjectToolByID(t, f, projecttask.ID)
		b, _ := json.Marshal(row["native_project"])
		var review projectReview
		if json.Unmarshal(b, &review) != nil || review.Candidate == nil || review.Review == "" {
			t.Fatal(row)
		}
		return review
	}
	has := func(op string) bool {
		t.Helper()
		tools, e := a.List(ctx)
		if e != nil {
			t.Fatal(e)
		}
		return slices.ContainsFunc(tools, func(tool mcptools.Tool) bool { return tool.Name == wechatFilePrefix+op })
	}
	if has("read") {
		t.Fatal("implicit grant")
	}
	d := projectDecision{Action: "approve", Review: settings().Review, Targets: []string{"wechat"}, Writes: map[string][]string{"wechat": {"permanent_file"}}}
	if code, _ := f.request("PUT", nativeProjectRoute, d, true); code != 409 {
		t.Fatal("dangerous permission", code)
	}
	d.Writes["wechat"] = []string{"server_mkdir", "server_write", "server_edit", "server_copy", "server_move", "server_rename", "server_delete", "server_restore"}
	if code, body := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, body)
	}
	if has("read") {
		t.Fatal("message predates approval")
	}
	owner := original.Sender
	a.SetTrace(trace(owner, owner, "new-owner", time.Now().UTC()))
	if !has("write") || !has("read") || !has("move") || has("windows_process") {
		t.Fatal("wrong tools")
	}
	pin := a.MemoryResultAuthorization()
	call := func(op string, p map[string]any) string {
		t.Helper()
		b, _ := json.Marshal(p)
		v, e := a.Call(ctx, wechatFilePrefix+op, b)
		if e != nil {
			t.Fatal(op, e)
		}
		return v
	}
	change := func(op string, p map[string]any) tooltask.Receipt {
		t.Helper()
		var r tooltask.Receipt
		v := call(op, p)
		if json.Unmarshal([]byte(v), &r) != nil || r.State != "completed" {
			t.Fatal(v)
		}
		return r
	}
	type args = map[string]any
	change("mkdir", args{"path": "资料"})
	path := "资料/文本.txt"
	change("write", args{"path": path, "content": "synthetic-body"})
	var q projecttask.QueryReply
	read := func() args {
		t.Helper()
		v := call("read", args{"path": path, "include_sha256": true})
		if json.Unmarshal([]byte(v), &q) != nil || q.State != "completed" {
			t.Fatal(v)
		}
		return q.Result.(args)
	}
	first := read()
	if first["content"] != "synthetic-body" {
		t.Fatal(first)
	}
	change("edit", args{"path": path, "content": "edited", "expected_sha256": first["file_sha256"]})
	updated := read()
	change("copy", args{"path": "副本.txt", "source": path, "expected_sha256": updated["file_sha256"], "resource_version": updated["resource_version"]})
	for _, step := range [][3]string{{"rename", "副本.txt", "改名.txt"}, {"move", "改名.txt", "资料/移动.txt"}} {
		var copyQuery projecttask.QueryReply
		text := call("read", args{"path": step[1], "include_sha256": true})
		if json.Unmarshal([]byte(text), &copyQuery) != nil || copyQuery.State != "completed" {
			t.Fatal(text)
		}
		entry := copyQuery.Result.(args)
		change(step[0], args{"path": step[2], "source": step[1], "expected_sha256": entry["file_sha256"], "resource_version": entry["resource_version"]})
	}
	removed := change("delete", args{"path": path, "expected_sha256": updated["file_sha256"]})
	change("restore", args{"path": path, "expected_sha256": updated["file_sha256"], "restore_id": removed.TaskID})
	if read()["content"] != "edited" {
		t.Fatal("restore")
	}
	review := settings()
	b, _ := json.Marshal(review.WechatWrites)
	if len(review.WechatWrites) != 8 || !strings.HasPrefix(review.WechatWrites[0].Root, "WeChat Projects/") || strings.Contains(string(b), "synthetic-body") || !a.MemoryResultAuthorized(pin) {
		t.Fatal("history", string(b))
	}
	a.SetTrace(trace("fixture-room@chatroom", owner, "room", time.Now().UTC()))
	if has("write") || !has("read") {
		t.Fatal("group policy")
	}
	if v := call("read", args{"path": path}); strings.Contains(v, "edited") || strings.Contains(v, `"state":"completed"`) {
		t.Fatal("cross thread", v)
	}
	a.SetTrace(trace("fixture-room@chatroom", "other", "other", time.Now().UTC()))
	if has("read") {
		t.Fatal("wrong sender")
	}
	scope := a.projectScope
	a.SetTrace(trace(owner, owner, "pre-account", time.Now().UTC()))
	scope.account = map[string]time.Time{owner: time.Now().UTC(), "fixture-room@chatroom": time.Now().Add(-time.Minute)}
	if has("account_read") {
		t.Fatal("old message received a new grant")
	}
	a.SetTrace(trace("fixture-room@chatroom", owner, "group-account", time.Now().UTC()))
	if has("account_read") {
		t.Fatal("group received account read")
	}
	group, e := a.wechatFiles(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(group.dir, "shared.txt"), []byte("from-group"), 0600); e != nil {
		t.Fatal(e)
	}
	a.SetTrace(trace(owner, owner, "account", time.Now().UTC()))
	if !has("account_read") || !has("account_search") || has("account_write") || !has("write") {
		t.Fatal("account tools")
	}
	var found projecttask.QueryReply
	text := call("account_search", args{"mode": "name", "content": "shared.txt"})
	if json.Unmarshal([]byte(text), &found) != nil || found.State != "completed" {
		t.Fatal(text)
	}
	hits := found.Result.(args)["matches"].([]any)
	if len(hits) != 1 {
		t.Fatal(text)
	}
	rel := hits[0].(args)["path"].(string)
	if v := call("account_read", args{"path": rel}); !strings.Contains(v, "from-group") {
		t.Fatal(v)
	}
	if v := call("read", args{"path": rel}); strings.Contains(v, "from-group") {
		t.Fatal("registry overlap")
	}
	deny := func(op string, body args) {
		t.Helper()
		raw, _ := json.Marshal(body)
		if v, e := a.Call(ctx, wechatFilePrefix+op, raw); e == nil {
			t.Fatal(op, v)
		}
	}
	deny("account_write", args{"path": "new.txt", "content": "not-allowed"})
	if v := call("account_read", args{"path": "../another-account/shared.txt"}); strings.Contains(v, `"state":"completed"`) {
		t.Fatal(v)
	}
	accountPin := a.MemoryResultAuthorization()
	scope.account = nil
	if a.MemoryResultAuthorized(accountPin) || a.ValidateGenerationSources(ctx) == nil {
		t.Fatal("account result survived withdrawal")
	}
	deny("account_read", args{"path": rel})
	a.SetTrace(trace(owner, owner, "scope-again", time.Now().UTC()))
	if has("account_read") || !has("read") {
		t.Fatal("conversation grant lost")
	}
	// Grant a separate installed package without installing the legacy project plugin.
	host, item := installStatusFixture(t, f, "../../plugins/web-search")
	enabled, e := host.store.SetEnabled(ctx, item.Package.ID, item.Revision, true)
	if e != nil {
		t.Fatal(e)
	}
	worker := scope.worker
	worker.policy.Grants, worker.policy.ProjectReadGrants, worker.policy.ProjectWriteGrants = scope.reply, scope.read, scope.write
	chat := f.handler.chat
	previous := chat.wechat
	chat.wechat = &stationWechat{workers: map[string]*stationWechatWorker{worker.connectionID: worker}}
	defer func() { chat.wechat = previous }()
	state, e := readStationWechatOwner(worker, original.Account)
	if e != nil {
		t.Fatal(e)
	}
	grant := localSourceGrant{Scope: "wechat", PluginID: item.Package.ID, Revision: enabled.Revision, Digest: item.Digest, Checkout: true, Binding: wechatSourceBinding(state, owner, scope.reply[owner], scope.read[owner], scope.write[owner])}
	setSources(t, f, 200, grant)
	if has("sources") {
		t.Fatal("old source message")
	}
	a.SetTrace(trace("fixture-room@chatroom", owner, "no-source-group", time.Now().UTC()))
	if has("source_read") {
		t.Fatal("wrong thread source")
	}
	a.SetTrace(trace(owner, owner, "source", time.Now().UTC()))
	if !has("sources") || !has("checkout") || has("source_write") {
		t.Fatal("source grant missing")
	}
	if v := call("sources", args{}); !strings.Contains(v, item.Digest) {
		t.Fatal(v)
	}
	selector := args{"plugin_id": grant.PluginID, "package_digest": grant.Digest}
	request := args{"plugin_id": grant.PluginID, "package_digest": grant.Digest, "path": "plugin.json"}
	if v := call("source_read", request); !strings.Contains(v, "web-search") {
		t.Fatal(v)
	}
	deny("source_read", args{"plugin_id": grant.PluginID, "package_digest": grant.Digest, "path": "../private"})
	deny("checkout", args{"plugin_id": grant.PluginID, "package_digest": strings.Repeat("a", 64)})
	var copyResult args
	v := call("checkout", selector)
	if json.Unmarshal([]byte(v), &copyResult) != nil || copyResult["state"] != "created" {
		t.Fatal(v)
	}
	writes := settings().WechatWrites
	if len(writes) != 9 || writes[8].Op != wechatFilePrefix+"checkout" || writes[8].Task != copyResult["task_id"] || writes[8].State != "completed" {
		t.Fatal("checkout journal", writes)
	}
	copyPath := copyResult["path"].(string) + "/plugin.json"
	if !strings.HasPrefix(copyPath, "tool-sources/") {
		t.Fatal(v)
	}
	path = copyPath
	copyItem := read()
	change("edit", args{"path": path, "content": "kept-local-edit", "expected_sha256": copyItem["file_sha256"]})
	if v := call("checkout", selector); !strings.Contains(v, "existing") || read()["content"] != "kept-local-edit" {
		t.Fatal(v)
	}
	if v := call("source_read", request); strings.Contains(v, "kept-local-edit") {
		t.Fatal("modified installed source")
	}
	sourcePin := a.MemoryResultAuthorization()
	setSources(t, f, 200)
	if a.MemoryResultAuthorized(sourcePin) {
		t.Fatal("source result survived revoke")
	}
	a.SetTrace(trace(owner, owner, "after-source", time.Now().UTC()))
	if has("sources") || !has("read") || read()["content"] != "kept-local-edit" {
		t.Fatal("copy unavailable after revoke")
	}
	a.SetTrace(trace(owner, owner, "before-disable", time.Now().UTC()))
	if !has("read") {
		t.Fatal("missing")
	}
	merged := &publicToolAccess{primary: a, public: &publicToolAccessFixture{}}
	pin = merged.MemoryResultAuthorization()
	delivery := merged.ForkTools().(*publicToolAccess)
	delivery.SetTrace(a.trace)
	if !delivery.MemoryResultAuthorized(pin) || !merged.EphemeralToolResult(wechatFilePrefix+"read") {
		t.Fatal("delivery proof")
	}
	if code, body := f.request("PUT", nativeProjectRoute, projectDecision{Action: "disable", Revision: review.Revision}, true); code != 200 {
		t.Fatal(code, body)
	}
	if _, err := a.Call(ctx, wechatFilePrefix+"read", json.RawMessage(`{"path":"副本.txt"}`)); err == nil || delivery.MemoryResultAuthorized(pin) || has("read") {
		t.Fatal("revoked")
	}
}

func testWechatDocument(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, original companion.Input) {
	ctx := t.Context()
	root := a.projects.options.CatalogDirectory
	exe := filepath.Join(root, documentPackage, "Tool.exe")
	if _, err := os.Stat(exe); err != nil {
		t.Skip("extract the document-workshop preview beside project-development")
	}
	project := localProjectToolByID(t, f, projecttask.ID)["native_project"].(map[string]any)
	if code, msg := f.request("PUT", nativeProjectRoute, projectDecision{Action: "approve", Targets: []string{"wechat"}, Review: project["review"].(string)}, true); code != 200 {
		t.Fatal(code, msg)
	}
	scope := func() documentScope {
		raw, _ := json.Marshal(localProjectToolByID(t, f, documentPackage)["native_document"])
		var r documentReview
		if json.Unmarshal(raw, &r) != nil {
			t.Fatal("document review")
		}
		for _, item := range r.Apps {
			if item.Caller == "wechat" {
				return item
			}
		}
		t.Fatal("missing WeChat approval")
		return documentScope{}
	}
	list := func(op string) bool {
		rows, err := a.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(rows, func(v mcptools.Tool) bool { return v.Name == wechatFilePrefix+op })
	}
	owner := original.Sender
	a.SetTrace(trace(owner, owner, "before-doc", time.Now().UTC()))
	if !list("read") || list("document") {
		t.Fatal("implicit document access")
	}
	decision := documentDecision{Caller: "wechat", Action: "approve", Review: scope().Review}
	if code, msg := f.request("PUT", nativeDocumentRoute, decision, true); code != 200 {
		t.Fatal(code, msg)
	}
	if list("document") {
		t.Fatal("old message gained permission")
	}
	a.SetTrace(trace("fixture-room@chatroom", owner, "doc-group", time.Now().UTC()))
	if !list("read") || list("document") {
		t.Fatal("group scope")
	}
	a.projectScope.account = map[string]time.Time{owner: time.Now().Add(-time.Minute)}
	a.SetTrace(trace(owner, owner, "doc-owner", time.Now().UTC()))
	if !list("document") || !list("account_read") || list("account_document") {
		t.Fatal("incorrect private document scope")
	}
	if _, err := a.Call(ctx, wechatFilePrefix+"status", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	g, err := a.wechatFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	text := filepath.Join(t.TempDir(), "source.txt")
	if err = os.WriteFile(text, []byte("private-synthetic-2026"), 0600); err != nil {
		t.Fatal(err)
	}
	if b, e := exec.Command(exe, "create", "--input", text, "--output", filepath.Join(g.dir, "report.docx")).CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	args := json.RawMessage(`{"operation":"inspect","path":"report.docx"}`)
	if _, err = a.Call(ctx, wechatFilePrefix+"account_document", args); err == nil {
		t.Fatal("account cross-read")
	}
	got, err := a.Call(ctx, wechatFilePrefix+"document", args)
	if err != nil || !strings.Contains(got, "private-synthetic-2026") || strings.Contains(got, g.dir) {
		t.Fatal(err, got)
	}
	pin := a.MemoryResultAuthorization()
	if pin == "" || !a.MemoryResultAuthorized(pin) {
		t.Fatal("missing source")
	}
	if code, msg := f.request("PUT", nativeDocumentRoute, documentDecision{Caller: "wechat", Action: "disable", Revision: scope().Revision}, true); code != 200 {
		t.Fatal(code, msg)
	}
	if a.MemoryResultAuthorized(pin) || a.ValidateGenerationSources(ctx) == nil {
		t.Fatal("revoked result")
	}
	a.SetTrace(trace(owner, owner, "doc-after", time.Now().UTC()))
	if !list("read") || list("document") {
		t.Fatal("unrelated grant changed")
	}
}
