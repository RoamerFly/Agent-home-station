package station

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

func TestNativeProjectChanges(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_NATIVE_PREVIEW_ROOT to a clean project-development build")
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "项目开发"), os.DirFS(filepath.Join(root, "publictools", projecttask.ID))); err != nil {
		t.Fatal(err)
	}
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	decide := func(writes map[string][]string, want int) {
		t.Helper()
		row := localProjectToolByID(t, f, projecttask.ID)
		raw, _ := json.Marshal(row["native_project"])
		var v projectReview
		if json.Unmarshal(raw, &v) != nil || v.Candidate == nil || !v.Candidate.CanWrite {
			t.Fatal("missing write approval", string(raw))
		}
		d := projectDecision{Action: "approve", Revision: v.Revision, Review: v.Review, Targets: []string{"station", "bilibili", "douyin"}, Writes: writes}
		if code, out := f.request("PUT", nativeProjectRoute, d, true); code != want {
			t.Fatal(code, out)
		}
	}
	active := func() bool { return true }
	main := func(trace string) *localToolSet {
		x := noticeToolSet(t, f, trace, true)
		x.bindNativeProject(active)
		return x
	}
	allowed := func(x *localToolSet) string {
		t.Helper()
		tools, err := x.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			if tool.Name == nativeChangeName {
				return string(tool.InputSchema)
			}
		}
		return ""
	}
	sha := func(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
	type args = map[string]any
	request := func(op string, p args) args { return args{"operation": op, "parameters": p} }
	write := request("server_write", args{"path": "文档/示例.txt", "content": "abc123"})
	decide(nil, 200)
	old := main("readonly")
	if allowed(old) != "" {
		t.Fatal("read-only approval acquired write rights")
	}
	denyDirectoryCall(t, old, nativeChangeName, write)
	decide(map[string][]string{"wechat": {"server_edit"}}, 409)
	decide(map[string][]string{"station": {"server_delete_preview"}}, 409)
	decide(map[string][]string{"station": {"server_edit", "server_edit"}}, 409)
	decide(map[string][]string{"station": {"server_mkdir", "server_write", "server_edit"}, "bilibili": {"server_write"}}, 200)
	denyDirectoryCall(t, old, nativeChangeName, write)
	station := main("writes")
	bili := creatorDirectoryTools(t, f, "bilibili", "creator-write")
	dy := creatorDirectoryTools(t, f, "douyin", "creator-read")
	bili.bindNativeProject(active)
	dy.bindNativeProject(active)
	if got := allowed(bili); !strings.Contains(got, "server_write") || strings.Contains(got, "server_edit") || !json.Valid([]byte(got)) {
		t.Fatal(got)
	}
	if allowed(dy) != "" || !strings.Contains(allowed(station), "server_edit") {
		t.Fatal("wrong caller list")
	}
	denyDirectoryCall(t, dy, nativeChangeName, write)
	denyDirectoryCall(t, bili, nativeChangeName, request("server_mkdir", args{"path": "文档"}))
	denyDirectoryCall(t, station, nativeChangeName, request("server_write", args{"path": "../escape.txt", "content": "x"}))
	denyDirectoryCall(t, station, nativeChangeName, args{"caller": "station", "operation": "server_write", "parameters": write["parameters"]})
	grant, err := station.fileGrant(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	projects := filepath.Join(grant.Directory, "projects")
	call := func(x *localToolSet, name string, p args, state string) tooltask.Receipt {
		t.Helper()
		got := localWorkspaceToolCall(t, x, name, p)
		var r tooltask.Receipt
		if json.Unmarshal([]byte(got), &r) != nil || r.State != state || strings.Contains(got, dir) || strings.Contains(got, "abc123") {
			t.Fatalf("expected %s, got %s", state, got)
		}
		return r
	}
	change := func(x *localToolSet, p args) tooltask.Receipt {
		t.Helper()
		return call(x, nativeChangeName, p, "completed")
	}
	change(station, request("server_mkdir", args{"path": "文档/目录", "parents": true}))
	created := change(station, write)
	if len(created.TaskID) != 64 || len(created.Artifacts) != 1 || created.Artifacts[0].SHA256 != sha([]byte("abc123")) {
		t.Fatal(created)
	}
	file := filepath.Join(projects, "文档", "示例.txt")
	change(bili, request("server_write", args{"path": "单独.txt", "content": "creator"}))
	if _, err = os.Stat(filepath.Join(projects, "单独.txt")); !os.IsNotExist(err) {
		t.Fatal("cross-scope write")
	}
	status := args{"task_id": created.TaskID}
	call(bili, nativeTaskName, status, "rejected")
	call(station, nativeTaskName, status, "completed")
	edit := request("server_edit", args{"path": "文档/示例.txt", "expected_sha256": created.Artifacts[0].SHA256, "offset": 3, "length": 3, "content": "中文"})
	denyDirectoryCall(t, bili, nativeChangeName, edit)
	denyDirectoryCall(t, station, nativeChangeName, recycleInput("文档/示例.txt", sha([]byte("abc123")), ""))
	change(station, edit)
	// Same logical request, new key order and explicit default spelling.
	if got := localWorkspaceToolCall(t, station, nativeChangeName, request("server_write", args{"content": "abc123", "encoding": "utf8", "path": "文档/示例.txt"})); !strings.Contains(got, created.TaskID) || !strings.Contains(got, "needs_review") {
		t.Fatal(got)
	}
	later := main("conflicts")
	for _, p := range []args{edit, write} {
		got := localWorkspaceToolCall(t, later, nativeChangeName, p)
		if !strings.Contains(got, "resource_changed") && !strings.Contains(got, "already_exists") {
			t.Fatal(got)
		}
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "abc中文" {
		t.Fatal("conflict changed target", err)
	}
	// Drop the synthetic login exactly when the staged file exists, before
	// the CLI receives its final challenge response.
	interrupted := main("login-expired")
	expired := false
	interrupted.native.live = func() bool {
		list, _ := os.ReadDir(projects)
		for _, entry := range list {
			if strings.HasPrefix(entry.Name(), ".ahs-pending-") {
				expired = true
			}
		}
		return !expired
	}
	denyDirectoryCall(t, interrupted, nativeChangeName, request("server_write", args{"path": "blocked.txt", "content": "never"}))
	if _, err = os.Stat(filepath.Join(projects, "blocked.txt")); !expired || !os.IsNotExist(err) {
		t.Fatal("published after logout", expired, err)
	}
	if files, _ := filepath.Glob(filepath.Join(projects, ".ahs-pending-*")); len(files) > 0 {
		t.Fatal("staging leaked", files)
	}
	data := bytes.Repeat([]byte{0, 255, 1}, 33001)
	cut := 64001
	first := request("server_write", args{"path": "数据.bin", "encoding": "base64", "content": base64.StdEncoding.EncodeToString(data[:cut]), "upload": args{"id": "payload", "offset": 0, "total_bytes": len(data), "sha256": sha(data)}})
	head := call(main("chunk-one"), nativeChangeName, first, "partial")
	if head.Progress.Processed != int64(cut) {
		t.Fatal(head)
	}
	if _, err = os.Stat(filepath.Join(projects, "数据.bin")); !os.IsNotExist(err) {
		t.Fatal("early publication")
	}
	f = localRestartChat(t, f)
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	recovered := noticeToolSet(t, f, "writes", false)
	recovered.bindNativeProject(active)
	recovered.inspectOnly = true
	if allowed(recovered) != "" || !strings.Contains(recovered.AgentContext(t.Context()), created.TaskID) {
		t.Fatalf("recovery or replay mismatch: %d checkpoints, bound=%v tracked=%v", len(recovered.run.Operations), recovered.native != nil, recovered.run.Tracked)
	}
	denyDirectoryCall(t, recovered, nativeChangeName, write)
	call(recovered, nativeTaskName, status, "completed")
	resumed := main("chunk-two")
	call(resumed, nativeTaskName, args{"task_id": head.TaskID}, "partial")
	probe := request("server_write", args{"path": "数据.bin", "encoding": "base64", "content": "", "upload": args{"id": "payload", "offset": 0, "total_bytes": len(data), "sha256": sha(data), "probe": true}})
	pos := call(resumed, nativeChangeName, probe, "partial")
	if pos.Progress.Processed != int64(cut) {
		t.Fatal("lost position", pos)
	}
	var params args
	if json.Unmarshal(head.Continuation, &params) != nil {
		t.Fatal(string(head.Continuation))
	}
	params["encoding"], params["content"] = "base64", base64.StdEncoding.EncodeToString(data[cut:])
	change(resumed, request("server_write", params))
	fresh := localWorkspaceToolCall(t, resumed, nativeChangeName, probe)
	if strings.Contains(fresh, pos.TaskID) || strings.Contains(fresh, `"state":"partial"`) {
		t.Fatal("stale probe result", fresh)
	}
	if got, err := os.ReadFile(filepath.Join(projects, "数据.bin")); err != nil || !bytes.Equal(got, data) {
		t.Fatal("resume mismatch", err)
	}
	// Exercise both branches of staged editing against an existing file.
	for _, abort := range []bool{true, false} {
		payload := "insert"
		uploadID := "edit-final"
		if abort {
			uploadID = "edit-abort"
		}
		chunk := request("server_edit", args{"path": "文档/示例.txt", "content": payload[:2], "expected_sha256": sha([]byte("abc中文")), "offset": 3, "length": 0, "upload": args{"id": uploadID, "total_bytes": len(payload), "offset": 0, "sha256": sha([]byte(payload))}})
		initial := call(main(uploadID), nativeChangeName, chunk, "partial")
		var rest args
		if err = json.Unmarshal(initial.Continuation, &rest); err != nil {
			t.Fatal(err)
		}
		if b, e := os.ReadFile(file); e != nil || string(b) != "abc中文" {
			t.Fatal("early edit", e)
		}
		next := main(uploadID + "-next")
		rest["content"] = payload[2:]
		if abort {
			rest["upload"].(args)["abort"] = true
			rest["content"] = ""
			call(next, nativeChangeName, request("server_edit", rest), "cancelled")
			if b, e := os.ReadFile(file); e != nil || string(b) != "abc中文" {
				t.Fatal("abort changed target", e)
			}
			delete(rest["upload"].(args), "abort")
			rest["content"] = payload[2:]
			if got := localWorkspaceToolCall(t, next, nativeChangeName, request("server_edit", rest)); !strings.Contains(got, "upload_closed") {
				t.Fatal(got)
			}
		} else {
			change(next, request("server_edit", rest))
			if b, e := os.ReadFile(file); e != nil || string(b) != "abcinsert中文" {
				t.Fatal("split edit mismatch", e)
			}
		}
	}
	calls := 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return &syntheticObservationModel{call: func(ctx context.Context, _ string, turns []map[string]string, tools []mcptools.Tool) (string, error) {
			calls++
			switch calls {
			case 1:
				return localToolCall("discover_tools", args{"query": nativeChangeName}), nil
			case 2:
				if !hasTool(tools, nativeChangeName) {
					return "", errors.New("missing write schema")
				}
				return localToolCall(nativeChangeName, request("server_write", args{"path": "模型.txt", "content": "local model example"})), nil
			case 3:
				if !strings.Contains(localModelHistory(turns), sha([]byte("local model example"))) {
					return "", errors.New("model did not receive verified digest")
				}
				return `{"action":"reply","messages":["合成项目已核验"],"reason":"synthetic"}`, nil
			}
			return "", errors.New("unexpected model repeat")
		}}, nil
	}
	if code, out := localChatSend(f, "native-create", "用项目开发工具新建一个测试文件"); code != 200 || calls != 3 {
		t.Fatal(code, calls, out)
	}
	modelFile := filepath.Join(projects, "模型.txt")
	if b, e := os.ReadFile(modelFile); e != nil || string(b) != "local model example" {
		t.Fatal("model write", e)
	}
	if err = os.WriteFile(modelFile, []byte("user changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if code, _ := localChatSend(f, "native-create", "用项目开发工具新建一个测试文件"); code != 200 || calls != 3 {
		t.Fatal("chat replay", code, calls)
	}
	if b, e := os.ReadFile(modelFile); e != nil || string(b) != "user changed" {
		t.Fatal("overwrote replacement", e)
	}
	decide(nil, 200)
	denyDirectoryCall(t, resumed, nativeTaskName, status)
	denyDirectoryCall(t, main("closed"), nativeChangeName, write)
}
