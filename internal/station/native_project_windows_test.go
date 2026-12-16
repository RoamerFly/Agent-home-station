package station

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

func TestNativeProjectApproval(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_NATIVE_PREVIEW_ROOT to a clean project-development build")
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	s := f.handler.chat.projectTools
	dir := t.TempDir()
	s.options.CatalogDirectory = dir
	pkg := filepath.Join(dir, "项目开发")
	if err := os.CopyFS(pkg, os.DirFS(filepath.Join(root, "publictools", projecttask.ID))); err != nil {
		t.Fatal(err)
	}
	review := func() projectReview {
		t.Helper()
		row := localProjectToolByID(t, f, projecttask.ID)
		raw, _ := json.Marshal(row["native_project"])
		var v projectReview
		if string(raw) == "null" || json.Unmarshal(raw, &v) != nil {
			t.Fatal(row)
		}
		return v
	}
	save := func(d projectDecision, want int) {
		t.Helper()
		if code, body := f.request("PUT", nativeProjectRoute, d, true); code != want {
			t.Fatal(code, body)
		}
	}
	live := true
	active := func() bool { return live }
	main := func(trace string) *localToolSet {
		x := noticeToolSet(t, f, trace, true)
		x.bindNativeProject(active)
		return x
	}
	has := func(x *localToolSet) bool {
		t.Helper()
		tools, err := x.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			if tool.Name == nativeQueryName {
				return true
			}
		}
		return false
	}
	before := main("before")
	if has(before) {
		t.Fatal("automatic grant")
	}
	v := review()
	if v.Candidate == nil || v.Review == "" || v.Approved != nil {
		t.Fatal(v)
	}
	d := projectDecision{Action: "approve", Review: v.Review, Targets: []string{"station", "bilibili"}}
	if code, _ := f.request("PUT", nativeProjectRoute, d, false); code != 403 {
		t.Fatal(code)
	}
	save(projectDecision{Action: "approve", Review: v.Review, Targets: []string{"unknown"}}, 409)
	save(d, 200)
	save(d, 409)
	if has(before) {
		t.Fatal("old turn acquired a grant")
	}
	v = review()
	if len(v.Active) != 2 {
		t.Fatal(v)
	}
	current := main("current")
	bili := creatorDirectoryTools(t, f, "bilibili", "bili")
	douyin := creatorDirectoryTools(t, f, "douyin", "douyin")
	bili.bindNativeProject(active)
	douyin.bindNativeProject(active)
	if !has(current) || !has(bili) || has(douyin) {
		t.Fatal("wrong model tool list")
	}
	read := map[string]any{"operation": "server_read", "parameters": map[string]any{"path": "test.txt", "encoding": "utf8"}}
	for x, want := range map[*localToolSet]bool{current: true, bili: true, douyin: false} {
		got := localWorkspaceToolCall(t, x, "station_tool_manage", map[string]string{"action": "status", "tool_id": projecttask.ID})
		if strings.Contains(got, `"station_authorized":true`) != want || strings.Contains(got, "native_project") || strings.Contains(got, v.Revision) {
			t.Fatal("wrong caller status", got)
		}
	}
	denyDirectoryCall(t, douyin, nativeQueryName, read)
	for x, token := range map[*localToolSet]string{current: "MAIN-ONLY", bili: "BILI-ONLY"} {
		grant, err := x.fileGrant(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(grant.Directory, "projects", "test.txt"), []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(x *localToolSet, args any, want string) {
		t.Helper()
		got := localWorkspaceToolCall(t, x, nativeQueryName, args)
		if !strings.Contains(got, want) || strings.Contains(got, dir) {
			t.Fatal(got)
		}
	}
	call(current, read, "MAIN-ONLY")
	call(bili, read, "BILI-ONLY")
	call(current, map[string]any{"operation": "server_status", "parameters": map[string]any{}}, "projects")
	call(current, map[string]any{"operation": "server_list", "parameters": map[string]any{"path": ".", "limit": 10000}}, "test.txt")
	call(current, map[string]any{"operation": "server_search", "parameters": map[string]any{"path": ".", "content": "MAIN"}}, "test.txt")
	call(current, map[string]any{"operation": "server_read", "parameters": map[string]any{"path": "../test.txt"}}, "rejected")
	denyDirectoryCall(t, current, nativeQueryName, map[string]any{"operation": "server_edit", "parameters": map[string]any{}})
	denyDirectoryCall(t, current, nativeQueryName, map[string]any{"operation": "server_status", "caller": "douyin", "parameters": map[string]any{}})
	access, _, err := current.nativeAccess(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	req := tooltask.Request{Protocol: 1, Caller: "station", Action: "query", TaskID: "read", Tool: projecttask.ID, Operation: "server_read", Resources: []string{"projects"}, Parameters: json.RawMessage(`{"path":"test.txt"}`)}
	version := current.native.approval.Targets["station"]
	if _, err = verifyProjectQuery(t.Context(), access, req, version, "", []byte(`{"state":"completed","result":"forged"}`)); err == nil {
		t.Fatal("forged result")
	}
	live = false
	denyDirectoryCall(t, current, nativeQueryName, read)
	live = true
	if err = access.Change("projects", "", []string{"list"}, false); err != nil {
		t.Fatal(err)
	}
	denyDirectoryCall(t, current, nativeQueryName, read)
	save(projectDecision{Action: "disable", Revision: v.Revision}, 200)
	if bili.ValidateGenerationSources(t.Context()) == nil || projectProbe(t.Context(), access, "") != "" {
		t.Fatal("revoked result")
	}
	v = review()
	d.Revision, d.Review, d.Targets = v.Revision, v.Review, []string{"station", "bilibili", "douyin"}
	save(d, 200)
	if bili.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("old session revived")
	}
	dyBefore := creatorDirectoryTools(t, f, "douyin", "dy-approved")
	dyBefore.bindNativeProject(active)
	call(dyBefore, map[string]any{"operation": "server_status", "parameters": map[string]any{}}, `"caller":"douyin"`)
	// Restart the host without the creator registrations.
	f = localRestartChat(t, f)
	s = f.handler.chat.projectTools
	s.options.CatalogDirectory = dir
	v = review()
	if len(v.Active) != 3 {
		t.Fatal("lost approval on restart", v)
	}
	calls := 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return &syntheticObservationModel{call: func(ctx context.Context, _ string, turns []map[string]string, tools []mcptools.Tool) (string, error) {
			calls++
			switch calls {
			case 1:
				return localToolCall("discover_tools", map[string]any{"query": nativeQueryName}), nil
			case 2:
				if !hasTool(tools, nativeQueryName) {
					return "", errors.New("missing native tool")
				}
				return localToolCall(nativeQueryName, read), nil
			case 3:
				if !strings.Contains(localModelHistory(turns), "MAIN-ONLY") {
					return "", errors.New("missing tool result")
				}
				if err := s.decideProject(ctx, projectDecision{Action: "disable", Revision: v.Revision}, active); err != nil {
					return "", err
				}
				return `{"action":"reply","messages":["禁止写入的项目查询结果"],"reason":"synthetic"}`, nil
			}
			return "", errors.New("unexpected model repeat")
		}}, nil
	}
	if code, out := localChatSend(f, "native-revoked", "读取独立项目开发目录中的文件"); code != 409 || calls != 3 {
		t.Fatalf("late revoke: %d %d %v", code, calls, out)
	}
	if _, page := f.request("GET", "/api/local/chat", nil, true); strings.Contains(localAppObservationJSONString(page), "禁止写入的项目查询结果") {
		t.Fatal("published stale result")
	}
	v = review()
	d.Revision, d.Review, d.Targets = v.Revision, v.Review, []string{"station", "douyin"}
	save(d, 200)
	dy := creatorDirectoryTools(t, f, "douyin", "dy-unmounted")
	dy.bindNativeProject(active)
	denyDirectoryCall(t, dy, nativeQueryName, read)
	after := main("after")
	if !has(after) {
		t.Fatal("fresh turn")
	}
	v = review()
	manifest := filepath.Join(pkg, "plugin.json")
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(manifest, append(original, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	changed := review()
	if len(changed.Active) != 0 || changed.Review == v.Review {
		t.Fatal("manifest change accepted")
	}
	denyDirectoryCall(t, after, nativeQueryName, read)
	save(projectDecision{Action: "approve", Revision: v.Revision, Review: v.Review, Targets: d.Targets}, 409)
	if err = os.WriteFile(manifest, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(pkg, filepath.Join(t.TempDir(), "removed")); err != nil {
		t.Fatal(err)
	}
	denyDirectoryCall(t, after, nativeQueryName, read)
	missing := review()
	if missing.Candidate != nil || len(missing.Active) != 0 || missing.Approved == nil {
		t.Fatal(missing)
	}
	save(projectDecision{Action: "approve", Revision: v.Revision, Review: v.Review, Targets: d.Targets}, 409)
	save(projectDecision{Action: "disable", Revision: v.Revision}, 200)
}
