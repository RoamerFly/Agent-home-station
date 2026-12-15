package admin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/plugins"
)

func artifactPipelineFixture(t *testing.T) (*webFixture, *permittedTools, *fakeTools, mediaAsset) {
	t.Helper()
	f, p := trustedAgent(t)
	native := &fakeTools{fakeNative: f.native}
	f.manager.native = native
	f.manager.mu.Lock()
	f.manager.config.Companion.Permissions.Remember = true
	f.manager.config.Companion.Permissions.SendFile = true
	f.manager.mu.Unlock()
	settings := f.manager.agent.config()
	settings.Enabled = true
	settings.Host.Mode = "files"
	if err := f.manager.agent.save(settings); err != nil {
		t.Fatal(err)
	}
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "wxid_owner", Sender: "wxid_owner", TraceID: "synthetic-attachment", Text: "把这个做成 PDF"})
	asset, err := f.manager.rememberAssetFormats(p.trace, assetOriginal{Data: []byte("synthetic immutable input"), MIME: "text/plain", Filename: "source.txt"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return f, p, native, asset
}

func TestArtifactPipelineCopiesInputStagesOutputAndNeverSends(t *testing.T) {
	_, p, native, asset := artifactPipelineFixture(t)
	got, err := p.MaterializeArtifactForTask(context.Background(), asset.ID, "synthetic-attachment", "")
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.ReadFile(got.InputPath)
	if err != nil || string(input) != "synthetic immutable input" || !strings.Contains(got.OutputDir, "tasks") {
		t.Fatal("materialized input wrong", string(input), got, err)
	}
	// The materialized input is a copy: changing it cannot mutate the retained
	// asset; generated content is only accepted from the dedicated output dir.
	if err = os.WriteFile(got.InputPath, []byte("edited copy"), 0600); err != nil {
		t.Fatal(err)
	}
	retained, err := p.manager.cachedAssetData(asset)
	if err != nil || string(retained) != "synthetic immutable input" {
		t.Fatal("source asset mutated", string(retained), err)
	}
	if err = os.WriteFile(filepath.Join(got.OutputDir, "result.pdf"), []byte("synthetic pdf product"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := p.PublishArtifactForTask(context.Background(), ArtifactPublishRequest{Path: "result.pdf"})
	if err != nil || !strings.Contains(result, `"staged_only":true`) || !strings.Contains(result, `"kind":"file"`) {
		t.Fatal("publish failed", result, err)
	}
	if native.submits.Load() != 0 {
		t.Fatal("artifact publish must not send WeChat", native.submits.Load())
	}
}

func TestArtifactPipelineRejectsCrossRequesterAndUnsafeOutput(t *testing.T) {
	_, p, _, asset := artifactPipelineFixture(t)
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "wxid_owner", Sender: "someone-else", TraceID: "other-request"})
	if _, err := p.MaterializeArtifactForTask(context.Background(), asset.ID, "", ""); err == nil {
		t.Fatal("other group/direct participant read source attachment")
	}
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "wxid_owner", Sender: "wxid_owner", TraceID: "synthetic-attachment"})
	materialized, err := p.MaterializeArtifactForTask(context.Background(), asset.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.PublishArtifactForTask(context.Background(), ArtifactPublishRequest{Path: "../source.txt"}); err == nil {
		t.Fatal("path traversal accepted")
	}
	if err = os.Symlink(materialized.InputPath, filepath.Join(materialized.OutputDir, "linked.pdf")); err == nil {
		if _, err = p.PublishArtifactForTask(context.Background(), ArtifactPublishRequest{Path: "linked.pdf"}); err == nil {
			t.Fatal("symlink output accepted")
		}
	}
}

func TestArtifactToolsAreDiscoverableAndUseNoLiveSend(t *testing.T) {
	_, p, native, asset := artifactPipelineFixture(t)
	names := map[string]bool{}
	for _, tool := range p.agentTools() {
		names[tool.Name] = true
	}
	if !names["artifact_materialize"] || !names["artifact_publish"] {
		t.Fatal("artifact host tools not discoverable", names)
	}
	raw, _ := json.Marshal(map[string]string{"asset_id": asset.ID, "source_message_id": "synthetic-attachment"})
	result, err := p.callAgent(context.Background(), "artifact_materialize", raw)
	if err != nil || !strings.Contains(result, `"original_immutable":true`) || native.submits.Load() != 0 {
		t.Fatal("tool materialization wrong", result, err, native.submits.Load())
	}
}

func TestArtifactPipelineRetainsAttachmentAcrossFollowupAndStagesOnlyPDF(t *testing.T) {
	_, p, native, source := artifactPipelineFixture(t)
	// This simulates the normal chat shape: a user first sends an attachment,
	// then, in a later message, asks for a converted result.  The follow-up is
	// deliberately a different trace so the pipeline cannot accidentally depend
	// on in-memory state from the receipt event.
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "wxid_owner", Sender: "wxid_owner", TraceID: "synthetic-convert-request", Text: "用 Word 重建并只发 PDF"})
	materialized, err := p.MaterializeArtifactForTask(context.Background(), source.ID, "synthetic-attachment", "")
	if err != nil {
		t.Fatal("later request lost retained original", err)
	}
	if err = os.WriteFile(filepath.Join(materialized.OutputDir, "rebuilt.docx"), []byte("synthetic editable docx"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(materialized.OutputDir, "rebuilt.pdf"), []byte("%PDF-synthetic product"), 0600); err != nil {
		t.Fatal(err)
	}
	// The requested delivery is PDF only.  DOCX remains the task-local editable
	// source and is not registered or exposed as a pending outbound medium.
	result, err := p.PublishArtifactForTask(context.Background(), ArtifactPublishRequest{Path: "rebuilt.pdf", Title: "rebuilt.pdf", TaskID: materialized.TaskID})
	if err != nil || !strings.Contains(result, `"title":"rebuilt.pdf"`) || strings.Contains(result, "rebuilt.docx") {
		t.Fatal("PDF-only staging failed", result, err)
	}
	if native.submits.Load() != 0 {
		t.Fatal("normal conversion preparation unexpectedly sent WeChat", native.submits.Load())
	}
	items, err := p.manager.loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	var pdfFound, docxFound bool
	for _, item := range items {
		pdfFound = pdfFound || item.Filename == "rebuilt.pdf" && item.FirstRequest != nil && item.FirstRequest.TraceID == "synthetic-convert-request"
		docxFound = docxFound || item.Filename == "rebuilt.docx"
	}
	if !pdfFound || docxFound {
		t.Fatal("wrong artifact retention", items)
	}
}

func TestArtifactPipelineCannotCrossConversationOrTask(t *testing.T) {
	_, p, _, asset := artifactPipelineFixture(t)
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "other@chatroom", Sender: "wxid_owner", TraceID: "other-thread"})
	if _, err := p.MaterializeArtifactForTask(context.Background(), asset.ID, "synthetic-attachment", ""); err == nil {
		t.Fatal("attachment crossed conversation boundary")
	}
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "wxid_owner", Sender: "wxid_owner", TraceID: "new-request", TaskID: "task-a"})
	if _, err := p.MaterializeArtifactForTask(context.Background(), asset.ID, "", "task-b"); err == nil {
		t.Fatal("caller selected another task id")
	}
}

func TestBuiltInWechatFileTransportDoesNotDependOnDocumentPlugin(t *testing.T) {
	_, p, native, _ := artifactPipelineFixture(t)
	if tools := p.documentTools(); len(tools) != 0 {
		t.Fatal("fixture unexpectedly has the optional document plugin", tools)
	}
	communication := map[string]bool{}
	for _, tool := range p.wechatCommunicationTools() {
		communication[tool.Name] = true
	}
	// File receipt is available to an authorized current conversation.  Sending
	// a prepared current-reply attachment stays in the core final-reply path;
	// the owner-only cross-conversation transport is separately discoverable
	// only when cross-conversation permission is granted.
	if !communication["wechat_file_read"] || !communication["wechat_delivery_status"] {
		t.Fatal("core file transport hidden by absent processor", communication)
	}
	registered := map[string]bool{}
	for _, capability := range p.capabilities() {
		registered[capability.id] = true
	}
	if !registered["wechat-communication"] || !registered["workspace-agent"] || registered["workspace-agent-wechat"] {
		t.Fatal("built-in communication capability grouping invalid", registered)
	}
	result, err := p.stageOutputWithAsset(context.Background(), plugins.Output{Media: []plugins.MediaResult{{Kind: "file", Data: []byte("synthetic ordinary file"), MIMEType: "text/plain", Filename: "ordinary.txt"}}}, nil)
	if err != nil || !strings.Contains(result, `"kind":"file"`) {
		t.Fatal("built-in file staging failed", result, err)
	}
	if native.submits.Load() != 0 {
		t.Fatal("staging a normal file submitted a WeChat send", native.submits.Load())
	}
}

func TestPluginCenterListsUninstallableCoreWechatFileTransport(t *testing.T) {
	f := setup(t)
	f.login()
	code, body, _ := f.request("GET", "/api/plugin-packages", nil, true, true)
	if code != 200 || !strings.Contains(string(body), "微信文件收发（内置）") || !strings.Contains(string(body), `"uninstallable":false`) || !strings.Contains(string(body), "已授权会话") {
		t.Fatalf("plugin center did not describe core transport: %d %s", code, body)
	}
}

func TestArtifactScriptWorkspacePublishesSameTaskOutput(t *testing.T) {
	_, p, n, a := artifactPipelineFixture(t)
	raw, _ := json.Marshal(map[string]string{"asset_id": a.ID})
	result, err := p.callArtifact(t.Context(), "artifact_workspace", raw)
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Input  string `json:"input_path"`
		Output string `json:"output_dir"`
		Task   string `json:"task_id"`
	}
	if json.Unmarshal([]byte(result), &w) != nil || w.Input == "" || w.Output == "" || w.Task == "" {
		t.Fatal(result)
	}
	if err = os.WriteFile(filepath.Join(w.Output, "script-result.txt"), []byte("synthetic script output"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = p.PublishArtifactForTask(t.Context(), ArtifactPublishRequest{Path: "script-result.txt", TaskID: w.Task}); err != nil {
		t.Fatal(err)
	}
	if n.submits.Load() != 0 {
		t.Fatal("workspace publishing sent a message")
	}
}

// Opt-in real Windows script execution through the Agent's normal tools.
func TestArtifactScriptRealWindowsExecution(t *testing.T) {
	configPath := os.Getenv("WECHAT_WINDOWS_TEST_CONFIG")
	if configPath == "" {
		t.Skip("requires local Windows broker")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var windows agenthost.WindowsConfig
	if json.Unmarshal(data, &windows) != nil {
		t.Fatal("invalid broker config")
	}
	f, p, n, _ := artifactPipelineFixture(t)
	defer f.manager.processes.Close()
	installProjectPluginTestRuntime(t, p)
	settings := f.manager.agent.config()
	settings.Host.Mode = "full"
	settings.Host.Windows = &windows
	if err = f.manager.agent.save(settings); err != nil {
		t.Fatal(err)
	}
	raw, err := p.Call(t.Context(), "artifact_workspace", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Output string `json:"output_dir"`
		Script string `json:"script_dir"`
		Task   string `json:"task_id"`
	}
	if json.Unmarshal([]byte(raw), &w) != nil {
		t.Fatal(raw)
	}
	script := filepath.Join(w.Script, "generate.py")
	content := "from pathlib import Path\nPath(__file__).parent.joinpath('output','result.txt').write_text('generated by real Python',encoding='utf-8')\nimport sys; print('synthetic diagnostic',file=sys.stderr)\n"
	args, _ := json.Marshal(map[string]any{"path": script, "content": content})
	written, err := p.Call(t.Context(), "server_write", args)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(script); err != nil {
		t.Fatalf("script missing: %s %v", written, err)
	}
	args, _ = json.Marshal(map[string]any{"action": "start", "path": w.Script, "argv": []string{filepath.Join(filepath.Dir(windows.Pythonw), "python.exe"), "-I", `\\?\` + script}, "request_key": "document-script-real", "timeout_seconds": 30})
	raw, err = p.Call(t.Context(), "server_windows_process", args)
	if err != nil {
		t.Fatal(err)
	}
	var started struct {
		ID string `json:"id"`
	}
	json.Unmarshal([]byte(raw), &started)
	if started.ID == "" {
		t.Fatal(raw)
	}
	deadline := time.Now().Add(40 * time.Second)
	for {
		job, e := f.manager.processes.Status(agentID(p.trace.Account, p.trace.Thread, p.trace.Sender), started.ID, false)
		if e != nil {
			t.Fatal(e)
		}
		if job.State != "running" {
			if job.ExitCode != 0 || !strings.Contains(job.Output, "synthetic diagnostic") {
				t.Fatal(job)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("script timed out")
		}
		time.Sleep(100 * time.Millisecond)
	}
	product, err := os.ReadFile(filepath.Join(w.Output, "result.txt"))
	if err != nil || string(product) != "generated by real Python" {
		t.Fatal(string(product), err)
	}
	if _, err = p.PublishArtifactForTask(t.Context(), ArtifactPublishRequest{Path: "result.txt", TaskID: w.Task}); err != nil {
		t.Fatal(err)
	}
	if n.submits.Load() != 0 {
		t.Fatal("unexpected WeChat send")
	}
}

func registerArtifactTask(t *testing.T, p *permittedTools, id string) agentTask {
	t.Helper()
	task, err := p.manager.agent.saveTask(agentTask{ID: id, Account: p.trace.Account, Thread: p.trace.Thread, Sender: p.trace.Sender, State: "running"})
	if err != nil {
		t.Fatal(err)
	}
	p.trace.TaskID = task.ID
	return task
}

func TestLearningDirectoryStableAcrossTasks(t *testing.T) {
	_, p, _, _ := artifactPipelineFixture(t)
	registerArtifactTask(t, p, "learn-first")
	first, err := p.artifactWorkspace(t.Context(), json.RawMessage(`{"task_id":"learn-first"}`))
	if err != nil {
		t.Fatal(err)
	}
	registerArtifactTask(t, p, "apply-later")
	second, err := p.artifactWorkspace(t.Context(), json.RawMessage(`{"task_id":"apply-later"}`))
	if err != nil {
		t.Fatal(err)
	}
	var a, b map[string]any
	if json.Unmarshal([]byte(first), &a) != nil || json.Unmarshal([]byte(second), &b) != nil {
		t.Fatal("invalid workspace")
	}
	if a["learning_dir"] == nil || a["learning_dir"] != b["learning_dir"] || a["output_dir"] == b["output_dir"] {
		t.Fatalf("learning must persist while outputs are task specific: %v %v", a, b)
	}
}

func TestRecoverDocumentInputs(t *testing.T) {
	_, p, _, other := artifactPipelineFixture(t)
	registerArtifactTask(t, p, "restore-document")
	a, e := p.manager.rememberAssetFormats(p.trace, assetOriginal{Data: []byte("task input"), MIME: "text/plain", Filename: "current.txt"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	task, e := p.artifactTaskKey("")
	if e != nil {
		t.Fatal(e)
	}
	old := filepath.Join(p.executionContext().Conversation, "tasks", task)
	if e = ensureManaged(filepath.Join(old, "input"), filepath.Join(old, "output")); e != nil {
		t.Fatal(e)
	}
	put := func(path, text string) {
		if e := os.WriteFile(filepath.Join(old, path), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	put("generate.py", "untrusted")
	put("output/result.txt", "untrusted")
	put("input/"+taskInputName(other), "synthetic immutable input")
	put("input/"+taskInputName(a), "bad input!")
	if got, e := p.recoverDocumentInputs(t.Context(), task); e != nil || len(got) != 0 {
		t.Fatal(got, e)
	}
	put("input/"+taskInputName(a), "task input")
	for range 2 {
		raw, e := p.artifactWorkspace(t.Context(), json.RawMessage(`{}`))
		if e != nil || !strings.Contains(raw, "recovered_inputs") || !strings.Contains(raw, a.ID) {
			t.Fatal(raw, e)
		}
	}
	in, out, e := p.artifactTaskPaths(task)
	if e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(filepath.Join(in, taskInputName(a))); e != nil || string(b) != "task input" {
		t.Fatal(e)
	}
	for _, name := range []string{filepath.Join(in, taskInputName(other)), filepath.Join(out, "result.txt"), filepath.Join(filepath.Dir(out), "generate.py")} {
		if _, e := os.Stat(name); !os.IsNotExist(e) {
			t.Fatal(name, e)
		}
	}
	p.trace.Sender = "someone-else"
	if _, e := p.recoverDocumentInputs(t.Context(), task); e == nil {
		t.Fatal("foreign requester")
	}
}
