package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

func TestNativeProjectHistory(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("use a clean project tool build")
	}
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, projecttask.ID), os.DirFS(filepath.Join(root, "publictools", projecttask.ID))); err != nil {
		t.Fatal(err)
	}
	f := registeredCreatorFixture(t, "bilibili")
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	type args = map[string]any
	var revision string
	decide := func(action string) {
		t.Helper()
		row := localProjectToolByID(t, f, projecttask.ID)
		data, _ := json.Marshal(row["native_project"])
		var v projectReview
		if json.Unmarshal(data, &v) != nil || v.Review == "" {
			t.Fatal(row)
		}
		d := projectDecision{Revision: v.Revision, Action: action}
		if action == "approve" {
			d.Review = v.Review
			d.Targets = []string{"station", "bilibili"}
			d.Writes = map[string][]string{"station": {"server_write"}, "bilibili": {"server_write"}}
		}
		if code, out := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
			t.Fatal(code, out)
		}
		a, err := f.handler.chat.projectTools.readProjectApproval()
		if err != nil || a.Revision == revision {
			t.Fatal(err)
		}
		revision = a.Revision
	}
	history := func(caller, action, id, confirmation string, want int) args {
		t.Helper()
		code, out := f.request("POST", retiredProjectRoute, args{"revision": revision, "caller": caller, "action": action, "task_id": id, "confirmation": confirmation}, true)
		data, _ := json.Marshal(out)
		if code != want || strings.Contains(string(data), "payload-id") || strings.Contains(string(data), "private-bytes") || strings.Contains(string(data), dir) {
			t.Fatal(action, code, out)
		}
		return out
	}
	start := func(trace string, bili bool) (string, projecttask.Access) {
		var x *localToolSet
		if bili {
			x = creatorDirectoryTools(t, f, "bilibili", trace)
		} else {
			x = noticeToolSet(t, f, trace, true)
		}
		x.bindNativeProject(func() bool { return true })
		a, _, e := x.nativeAccess(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		reply := localWorkspaceToolCall(t, x, nativeChangeName, args{"operation": "server_write", "parameters": args{"path": "历史.txt", "content": "private-bytes", "upload": args{"id": "payload-id", "offset": 0, "total_bytes": 14, "sha256": controlSHA([]byte("private-bytes!"))}}})
		var r tooltask.Receipt
		if json.Unmarshal([]byte(reply), &r) != nil || r.State != "partial" {
			t.Fatal(reply)
		}
		return r.TaskID, a
	}
	payload := func(a projecttask.Access) string {
		matches, e := filepath.Glob(filepath.Join(a.State, "component-tasks", projecttask.ID, "uploads", "*", "payload"))
		if e != nil || len(matches) != 1 {
			t.Fatal(matches, e)
		}
		return matches[0]
	}
	decide("approve")
	first, a := start("first-old", false)
	oldFile := payload(a)
	other, b := start("creator-old", true)
	x := noticeToolSet(t, f, "complete", true)
	x.bindNativeProject(func() bool { return true })
	grant, e := x.fileGrant(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	whole := localWorkspaceToolCall(t, x, nativeChangeName, args{"operation": "server_write", "parameters": args{"path": "保留.txt", "content": "keep"}})
	var r tooltask.Receipt
	if json.Unmarshal([]byte(whole), &r) != nil || r.State != "completed" {
		t.Fatal(whole)
	}
	history("station", "preview", first, "", 409)
	if code, _ := f.request("POST", retiredProjectRoute, args{"revision": revision, "caller": "station", "action": "list"}, false); code != 403 {
		t.Fatal(code)
	}
	decide("approve")
	second, newAccess := start("replacement", false)
	history("station", "preview", second, "", 409)
	history("bilibili", "preview", first, "", 409)
	history("station", "preview", other, "", 409)
	history("station", "recover", first, "", 409)
	if v := history("station", "preview", r.TaskID, "", 200); v["state"] != "completed" || v["path"] != "保留.txt" || v["cleanup"] != nil {
		t.Fatal(v)
	}
	if got := history("bilibili", "preview", other, "", 200); got["state"] != "partial" {
		t.Fatal(got)
	}
	if got := history("station", "list", "", "", 200); len(got["items"].([]any)) != 2 {
		t.Fatal(got)
	}
	if code, out := f.request("POST", retiredProjectRoute, args{"revision": revision, "caller": "station", "action": "list", "limit": 1}, true); code != 200 || out["next_cursor"] == "" {
		t.Fatal(code, out)
	} else {
		if code, next := f.request("POST", retiredProjectRoute, args{"revision": revision, "caller": "station", "action": "list", "limit": 20, "cursor": out["next_cursor"]}, true); code != 200 || len(next["items"].([]any)) != 1 || next["next_cursor"] != "" {
			t.Fatal(code, next)
		}
	}
	preview := func(id string) string {
		t.Helper()
		v := history("station", "preview", id, "", 200)
		c, ok := v["cleanup"].(args)
		if !ok || c["bytes"] != float64(13) || c["removed"] != false || v["state"] != "partial" || v["path"] != "历史.txt" {
			t.Fatal(v)
		}
		return c["confirmation"].(string)
	}
	token := preview(first)
	decide("disable")
	history("station", "cleanup", first, token, 409)
	token = preview(first)
	f = localRestartChat(t, f) // no project package in the new catalog
	if localProjectToolByID(t, f, projecttask.ID)["native_project"] == nil {
		t.Fatal("missing owner history after package removal")
	}
	history("station", "cleanup", first, token, 409)
	token = preview(first)
	history("station", "cleanup", second, token, 409)
	unlock, e := hostfile.Lock(filepath.Join(filepath.Dir(oldFile), "transfer.lock"))
	if e != nil {
		t.Fatal(e)
	}
	v := history("station", "preview", first, "", 200)
	history("station", "cleanup", first, token, 409)
	unlock()
	if v["cleanup"] != nil {
		t.Fatal("locked upload", v)
	}
	if data, e := os.ReadFile(oldFile); e != nil || string(data) != "private-bytes" {
		t.Fatal(e)
	}
	removed := history("station", "cleanup", first, token, 200)
	if removed["cleanup"].(args)["removed"] != true {
		t.Fatal(removed)
	}
	history("station", "cleanup", first, token, 409)
	if _, e := os.Stat(oldFile); !os.IsNotExist(e) {
		t.Fatal("old upload retained")
	}
	if projectProbe(t.Context(), a, "") != "" {
		t.Fatal("scope revived")
	}
	for _, otherFile := range []string{payload(b), payload(newAccess)} {
		if data, e := os.ReadFile(otherFile); e != nil || string(data) != "private-bytes" {
			t.Fatal("unrelated transfer", e)
		}
	}
	if data, e := os.ReadFile(filepath.Join(grant.Directory, "projects", "保留.txt")); e != nil || string(data) != "keep" {
		t.Fatal("project changed", e)
	}
	token = preview(second)
	store, in, e := f.handler.chat.conversation()
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Clear(companion.ScopeID(in.Channel, in.Account, in.Thread)); e != nil {
		t.Fatal(e)
	}
	history("station", "cleanup", second, token, 409)
	if got := history("station", "list", "", "", 200); len(got["items"].([]any)) != 0 {
		t.Fatal(got)
	}
	history("bilibili", "preview", other, "", 200)
	identity := f.handler.home.identity
	paused, e := identity.SetHomeAccess(grant.Revision, false)
	if e != nil {
		t.Fatal(e)
	}
	history("bilibili", "preview", other, "", 409)
	if _, e = identity.SetHomeAccess(paused.LocalOwner.Revision, true); e != nil {
		t.Fatal(e)
	}
	history("bilibili", "preview", other, "", 409)
}

// Interrupt a real, instrumented child after sealing the transfer and moving
// the original. The owner history view must not bypass recover's safeguards.
func TestNativeProjectHistoryInterrupted(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("use a clean project tool build")
	}
	dir := t.TempDir()
	marker := controlFixtureBuild(t, root, dir)
	f := registeredCreatorFixture(t, "bilibili")
	s := f.handler.chat.projectTools
	s.options.CatalogDirectory = dir
	row := localProjectToolByID(t, f, projecttask.ID)
	data, _ := json.Marshal(row["native_project"])
	var v projectReview
	if json.Unmarshal(data, &v) != nil || v.Review == "" {
		t.Fatal(row)
	}
	d := projectDecision{Action: "approve", Revision: v.Revision, Review: v.Review, Targets: []string{"station"}, Writes: map[string][]string{"station": {"server_edit"}}}
	if code, out := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, out)
	}
	turn := func(trace string) *localToolSet {
		x := noticeToolSet(t, f, trace, true)
		x.bindNativeProject(func() bool { return true })
		return x
	}
	initial := turn("open-history")
	grant, err := initial.fileGrant(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(grant.Directory, "projects")
	path := filepath.Join(folder, "original.txt")
	content := []byte("original")
	if err = os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	type args = map[string]any
	payload := "changed"
	request := func(p args) args { return args{"operation": "server_edit", "parameters": p} }
	first := localWorkspaceToolCall(t, initial, nativeChangeName, request(args{"path": "original.txt", "expected_sha256": controlSHA(content), "content": payload[:3], "upload": args{"id": "staging", "offset": 0, "total_bytes": len(payload), "sha256": controlSHA([]byte(payload))}}))
	var r tooltask.Receipt
	var next args
	if json.Unmarshal([]byte(first), &r) != nil || r.State != "partial" || json.Unmarshal(r.Continuation, &next) != nil {
		t.Fatal(first)
	}
	next["content"] = payload[3:]
	if err = os.WriteFile(marker, []byte("original_moved"), 0600); err != nil {
		t.Fatal(err)
	}
	last := turn("close-history")
	denyDirectoryCall(t, last, nativeChangeName, request(next))
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("child did not stop during rename", e)
	}
	access := s.projectAccess(initial.native.approval, "station")
	if code, out := f.request("PUT", nativeProjectRoute, projectDecision{Action: "disable", Revision: initial.native.approval.Revision}, true); code != 200 {
		t.Fatal(code, out)
	}
	current, err := s.readProjectApproval()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{r.TaskID, last.run.Operations[0].Target} {
		p := args{"caller": "station", "revision": current.Revision, "action": "preview", "task_id": id}
		if code, out := f.request("POST", retiredProjectRoute, p, true); code != 200 || out["cleanup"] != nil || out["segmented"] != true {
			t.Fatal(code, out)
		}
		p["action"], p["confirmation"] = "cleanup", strings.Repeat("a", 64)
		if code, _ := f.request("POST", retiredProjectRoute, p, true); code != 409 {
			t.Fatal(code)
		}
	}
	staged, _ := filepath.Glob(filepath.Join(access.State, "component-tasks", projecttask.ID, "uploads", "*", "payload"))
	pending, _ := filepath.Glob(filepath.Join(folder, ".ahs-pending-*"))
	if len(staged) != 1 || len(pending) < 2 {
		t.Fatal("lost evidence", pending, staged)
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("old session restored a file")
	}
}
