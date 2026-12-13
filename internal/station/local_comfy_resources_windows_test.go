package station

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func scopedComfyFixture(t *testing.T) (*localHomeFixture, localComfyRegistration) {
	t.Helper()
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	r := comfyFixtureRegistration(t, f)
	if code, _ := f.request("PUT", comfyDeploymentRoute, comfyDeploymentInput("unconfigured", r), true); code != 200 {
		t.Fatal(code)
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	setUpLocalComfyChat(t, f, &syntheticLocalComfy{root: r.Workflows, fish: record.FishID})
	return f, r
}

func TestLocalComfyScopedResources(t *testing.T) {
	f, r := scopedComfyFixture(t)
	models := filepath.Join(r.Models, "checkpoints")
	if err := os.MkdirAll(models, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fixture.safetensors", "private.txt", ".hidden.pt"} {
		if err := os.WriteFile(filepath.Join(models, name), []byte("model-secret"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	owner := noticeToolSet(t, f, "comfy-owner-files", true)
	call := func(name string, args any) string { return localWorkspaceToolCall(t, owner, name, args) }
	status := call("server_status", map[string]any{})
	roots := call(localComfyFilesTool, map[string]string{"action": "roots"})
	if !strings.Contains(status, `"comfyui":`) || !strings.Contains(roots, "authorization_version") || !strings.Contains(roots, `"models"`) || strings.Contains(roots, strings.ReplaceAll(r.Models, `\`, `\\`)) {
		t.Fatalf("unexpected directory projection %.480s", roots)
	}
	for _, root := range []string{"runtime", "custom_nodes", "workflows", "models", "model_library"} {
		denyDirectoryCall(t, owner, localComfyFilesTool, map[string]string{"root": root, "action": "write", "path": "example.json", "content": "{}"})
	}
	for _, path := range []string{"templates/comfyui/registry.json", "Temp/../other.json", "other.json", "Temp/file.exe"} {
		denyDirectoryCall(t, owner, localComfyFilesTool, map[string]string{"root": "home", "action": "write", "path": path, "content": "{}"})
	}
	for _, result := range []string{call(localComfyFilesTool, map[string]any{"root": "models", "action": "list", "path": "checkpoints", "limit": int64(1<<63 - 1)}), call(localComfyModelsTool, map[string]any{"limit": int64(1<<63 - 1)})} {
		if !strings.Contains(result, "fixture.safetensors") || strings.Contains(result, "private.txt") || strings.Contains(result, "hidden.pt") {
			t.Fatalf("inventory %.300s", result)
		}
	}
	meta := call(localComfyFilesTool, map[string]string{"root": "models", "action": "read", "path": "checkpoints/fixture.safetensors"})
	if strings.Contains(meta, "model-secret") || !strings.Contains(meta, `"metadata_only":true`) {
		t.Fatal(meta)
	}
	denyDirectoryCall(t, owner, localComfyFilesTool, map[string]string{"root": "models", "action": "read", "path": "checkpoints/private.txt"})

	const graph = `{"1":{"class_type":"EmptyImage","inputs":{"width":32,"height":24,"batch_size":1,"color":255}},"9":{"class_type":"SaveImage","inputs":{"images":["1",0],"filename_prefix":"owner-prefix"}}}`
	const path = "templates/comfyui/draft.json"
	write := map[string]string{"root": "home", "action": "write", "path": path, "content": graph}
	read := map[string]string{"root": "home", "action": "read", "path": path}
	call(localComfyFilesTool, write)
	denyDirectoryCall(t, owner, localComfyFilesTool, write)
	write["expected_sha256"] = strings.Repeat("a", 64)
	denyDirectoryCall(t, owner, localComfyFilesTool, write)
	write["expected_sha256"] = localComfyDigest([]byte(graph))
	call(localComfyFilesTool, write)
	register := map[string]any{"id": "private-smoke", "label": "Private graph", "graph": "draft.json", "save_node": "9", "parameters": []any{}}
	call(localComfyRegisterTool, register)
	if !strings.Contains(call(localComfyListTool, map[string]any{}), "private-smoke") {
		t.Fatal("missing workflow")
	}
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	public, err := f.handler.chat.projectTools.publicComfyWorkflows(t.Context(), record.FishID)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(public)
	if strings.Contains(string(encoded), "private-smoke") || !strings.Contains(string(encoded), "qwen21-text-to-image-hq") {
		t.Fatal("native shared catalog")
	}
	if _, err := f.handler.chat.projectTools.submitPublicComfy(t.Context(), record.FishID, "test-forbidden", "private-smoke", nil); err == nil || !strings.Contains(err.Error(), "未获批准") {
		t.Fatal("native private submission", err)
	}
	bili := creatorDirectoryTools(t, f, "bilibili", "comfy-bili-files")
	douyin := creatorDirectoryTools(t, f, "douyin", "comfy-douyin-files")
	for _, tools := range []*localToolSet{bili, douyin} {
		denyDirectoryCall(t, tools, localComfyFilesTool, read)
		if strings.Contains(localWorkspaceToolCall(t, tools, localComfyListTool, map[string]any{}), "private-smoke") {
			t.Fatal("main catalog leaked")
		}
	}
	delete(write, "expected_sha256")
	write["content"] = strings.ReplaceAll(graph, "owner-prefix", "bili-prefix")
	localWorkspaceToolCall(t, bili, localComfyFilesTool, write)
	register["id"] = "bili-smoke"
	localWorkspaceToolCall(t, bili, localComfyRegisterTool, register)
	if !strings.Contains(localWorkspaceToolCall(t, bili, localComfyListTool, map[string]any{}), "bili-smoke") || !strings.Contains(call(localComfyFilesTool, read), "owner-prefix") {
		t.Fatal("scope mismatch")
	}
	denyDirectoryCall(t, douyin, localComfyFilesTool, read)
	const route = "/api/local/project-tools/comfyui/action"
	req := map[string]any{"request_id": "scope-comfy-read", "action": "files", "arguments": read}
	if code, _ := f.request("POST", route, req, true); code != 200 {
		t.Fatal("read", code)
	}
	store, in, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.LocalConversationRequest(t.Context(), in, "scope-comfy-read")
	if err != nil || saved == nil || len(saved.Messages) != 1 || saved.Messages[0] != `{"resource_checked":true}` {
		t.Fatal("raw content persisted", err)
	}
	if code, _ := f.request("POST", route, req, true); code != 409 {
		t.Fatal("replayed resource", code)
	}
	code, shared := f.request("POST", route, map[string]any{"request_id": "scope-comfy-shared", "action": "workflows", "shared_only": true}, true)
	data, _ := json.Marshal(shared)
	if code != 200 || strings.Contains(string(data), "private-smoke") || !strings.Contains(string(data), "smoke") {
		t.Fatalf("shared catalog: %d %.190s", code, data)
	}
	grants := f.handler.chat.grants.View()
	grants.Files = false
	if _, err := f.handler.chat.grants.Save(grants); err != nil {
		t.Fatal(err)
	}
	if owner.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("stale evidence accepted")
	}
	if code, _ := f.request("POST", route, req, true); code != 403 {
		t.Fatal("read after revoke", code)
	}
	fresh := noticeToolSet(t, f, "comfy-no-files", true)
	all, err := fresh.List(t.Context())
	if err != nil || hasTool(all, localComfyModelsTool) || hasTool(all, localComfyFilesTool) || hasTool(all, localComfyRegisterTool) {
		t.Fatal("revoked tools", err)
	}
	denyDirectoryCall(t, fresh, localComfyFilesTool, read)
	if result := localWorkspaceToolCall(t, fresh, localComfyListTool, map[string]any{}); !strings.Contains(result, "smoke") || strings.Contains(result, "private-smoke") {
		t.Fatal("media-only scope")
	}
}

func TestComfyStarterJunctionRefused(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(home, "Temp")
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if err := localComfyInstallStarters(filepath.Join(link, "starters")); err == nil {
		t.Fatal("starter junction accepted")
	}
	if err := (comfyFileInput{Content: "{}"}).write(t.Context(), home, filepath.Join("Temp", "test.json")); err == nil {
		t.Fatal("write followed junction")
	}
	if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
		t.Fatal("outside modified", err)
	}
}

func TestLocalComfyNodeJunctionRefused(t *testing.T) {
	root, external := t.TempDir(), t.TempDir()
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(root, "dependency"), external)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewComfyNodes(t.Context(), root, nil); err == nil {
		t.Fatal("junction in custom nodes approved")
	}
}
