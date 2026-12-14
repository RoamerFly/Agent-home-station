package station

import (
	"encoding/json"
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
