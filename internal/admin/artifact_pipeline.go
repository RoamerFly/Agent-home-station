package admin

// The artifact pipeline is deliberately a small host primitive.  It gives a
// document (or future) plugin a verified input copy and a single, auditable
// way to return a finished file to the normal media staging path.  It is not a
// second file system API and it never submits a WeChat send.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"wechat-bot/internal/documentmemory"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/plugins"
	"wechat-bot/internal/workspacefs"
)

const artifactPipelineMaxBytes int64 = 512 << 20

// ArtifactMaterialized is the only filesystem hand-off from retained chat
// material to a processor.  Paths are task-scoped and minted by the host.
type ArtifactMaterialized struct {
	AssetID   string
	TaskID    string
	InputPath string
	OutputDir string
	Filename  string
	MIME      string
	Bytes     int64
	SHA256    string
}

// ArtifactPublishRequest names a finished file in the current task output
// directory.  Path is intentionally a basename, not a filesystem path.
type ArtifactPublishRequest struct {
	parentAssetID string
	Path          string
	Title         string
	TaskID        string
}

func (p *permittedTools) artifactTools() []mcptools.Tool {
	if !p.artifactPipelineAllowed() {
		return nil
	}
	tools := []mcptools.Tool{agentTool("artifact_materialize", "把本会话已收到的 asset_id 准备给当前任务的文档处理器；来源可从 wechat_file_read 或 media_recent 获取。", `{"type":"object","properties":{"asset_id":{"type":"string","minLength":1,"maxLength":128},"source_message_id":{"type":"string","maxLength":512},"task_id":{"type":"string","maxLength":256}},"required":["asset_id"],"additionalProperties":false}`)}
	tools = append(tools, documentmemory.Tool("artifact_document_memory"))
	if p.artifactPipelineAllowed() {
		tools = append(tools, agentTool("artifact_render_document", "用本机 WPS 渲染生成的 DOCX，返回 PDF、指定页图像及页数，供版式检查；默认第 1 页。", `{"type":"object","properties":{"asset_id":{"type":"string"},"page":{"type":"integer","minimum":1}},"required":["asset_id"],"additionalProperties":false}`))
		tools = append(tools, agentTool("artifact_workspace", "创建本任务文档脚本目录，返回输入/输出目录、Python/SDK 路径及可复用笔记目录。可按 asset_id 带入附件；用 server_write 编写、server_windows_process 执行，完成后 artifact_publish 登记输出。", `{"type":"object","properties":{"asset_id":{"type":"string"},"source_message_id":{"type":"string"},"task_id":{"type":"string"}},"additionalProperties":false}`))
	}
	if p.manager.Config().Behavior.DirectImageInput {
		tools = append(tools, agentTool("artifact_view_image", "把原图或当前任务输出图片直接交给下一次模型请求。原图用 media_recent 的 asset_id；渲染图用输出目录内的 path。后续比较可再次调用。", `{"type":"object","properties":{"asset_id":{"type":"string"},"source_message_id":{"type":"string"},"path":{"type":"string"}},"additionalProperties":false}`))
	}
	if p.manager.Config().Companion.Permissions.SendFile {
		tools = append(tools, agentTool("artifact_publish", "登记当前任务已生成文件为待发送附件，返回 media.id。path 填输出文件名；视频默认原生视频，需要文件形式时用 media_reuse(kind=file)；登记后仍须发送。", `{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":512},"title":{"type":"string","maxLength":512},"task_id":{"type":"string","maxLength":256}},"required":["path"],"additionalProperties":false}`))
	}
	return tools
}

func (p *permittedTools) artifactTaskKey(requested string) (string, error) {
	key := p.trace.TaskID
	if key == "" {
		key = p.trace.OriginTraceID
	}
	if key == "" {
		key = p.trace.TraceID
	}
	if key == "" {
		return "", toolInputError("artifact_request_identity_missing")
	}
	derived := agentID("artifact-task", p.trace.Account, p.trace.Thread, p.trace.Sender, key)[:32]
	// A processor receives the derived, opaque task id from materialization and
	// must be able to return it at publish time.  Do not mistake it for a model
	// supplied cross-task identifier; the current raw task id is also accepted
	// for task continuations.
	if requested != "" && requested != derived && requested != p.trace.TaskID {
		return "", toolInputError("artifact_task_mismatch")
	}
	return derived, nil
}

func (p *permittedTools) artifactPipelineAllowed() bool {
	if !p.workspaceExecutionAllowed() {
		return false
	}
	c := p.manager.agent.config()
	return c.Host.Mode == "files" || c.Host.Mode == "full"
}

func (p *permittedTools) artifactTaskPaths(task string) (string, string, error) {
	if task == "" {
		return "", "", toolInputError("artifact_task_identity_missing")
	}
	base := filepath.Join(p.executionContext().Conversation, "tasks", task)
	in, out := filepath.Join(base, "input"), filepath.Join(base, "output")
	if err := ensureManaged(in, out); err != nil {
		return "", "", err
	}
	return in, out, nil
}

func sameArtifactRequester(a mediaAsset, sender string) bool {
	if a.FirstRequest != nil && a.FirstRequest.RequesterID == sender {
		return true
	}
	for _, r := range a.Requests {
		if r.RequesterID == sender {
			return true
		}
	}
	return false
}

// Private conversations can reuse files the bot itself delivered there.
func hasSentFileSource(a mediaAsset, source string) bool {
	for _, origin := range a.Requests {
		if origin.SentFile && (source == "" || origin.TraceID == source) {
			return true
		}
	}
	return false
}

func artifactHasSource(a mediaAsset, id string) bool {
	if id == "" {
		return true
	}
	if a.FirstRequest != nil && a.FirstRequest.TraceID == id {
		return true
	}
	for _, r := range a.Requests {
		if r.TraceID == id {
			return true
		}
	}
	return false
}

func (p *permittedTools) artifactAsset(id, sourceID string) (mediaAsset, error) {
	p.manager.assetMu.Lock()
	defer p.manager.assetMu.Unlock()
	items, err := p.manager.loadAssets()
	if err != nil {
		return mediaAsset{}, err
	}
	for _, a := range items {
		if a.ID != id || a.Account != p.trace.Account || a.Scope != assetScope(p.trace) || !p.songAccessible(context.Background(), a, items, true) {
			continue
		}
		if a.Hash == "" || !artifactHasSource(a, sourceID) {
			return mediaAsset{}, toolInputError("artifact_source_not_available")
		}
		// Members share retained files within the same group. The account and
		// conversation match above still prevents access across conversations.
		if !sameArtifactRequester(a, p.trace.Sender) && !strings.HasSuffix(p.trace.Thread, "@chatroom") && !hasSentFileSource(a, sourceID) {
			quote := p.trace.QuotedSource
			if quote == nil || quote.MessageID == "" || quote.Account != p.trace.Account || quote.Thread != p.trace.Thread || (sourceID != "" && sourceID != quote.MessageID) || !artifactHasSource(a, quote.MessageID) {
				return mediaAsset{}, toolInputError("artifact_requester_not_authorized")
			}
		}
		return a, nil
	}
	return mediaAsset{}, toolInputError("artifact_not_in_current_conversation")
}

func (p *permittedTools) MaterializeArtifactForTask(ctx context.Context, assetID, sourceMessageID, taskID string) (ArtifactMaterialized, error) {
	var zero ArtifactMaterialized
	if !p.artifactPipelineAllowed() {
		return zero, toolInputError("artifact_pipeline_not_authorized")
	}
	if strings.TrimSpace(assetID) == "" || len(sourceMessageID) > 512 {
		return zero, toolInputError("artifact_materialize_arguments_invalid")
	}
	task, err := p.artifactTaskKey(taskID)
	if err != nil {
		return zero, err
	}
	asset, err := p.artifactAsset(assetID, sourceMessageID)
	if err != nil {
		return zero, err
	}
	input, output, err := p.artifactTaskPaths(task)
	if err != nil {
		return zero, err
	}
	if !safeMediaFilename(asset.Filename) || asset.Bytes < 1 || asset.Bytes > artifactPipelineMaxBytes {
		return zero, toolInputError("artifact_source_metadata_invalid")
	}
	root, err := workspacefs.EnsurePath(input)
	if err != nil {
		return zero, err
	}
	defer root.Close()
	src, err := p.manager.openVerifiedAsset(ctx, asset)
	if err != nil {
		return zero, err
	}
	defer src.Close()
	// Keep the real filename in metadata. A bounded disk basename also works
	// for long WeChat attachment names inside Windows AppContainer paths.
	ext := filepath.Ext(asset.Filename)
	if len(ext) > 12 {
		ext = ".bin"
	}
	name := asset.Hash[:12] + ext
	if err = publishVerifiedStream(root, name, src, asset.Bytes, asset.Hash); err != nil {
		return zero, err
	}
	return ArtifactMaterialized{AssetID: asset.ID, TaskID: task, InputPath: filepath.Join(input, name), OutputDir: output, Filename: asset.Filename, MIME: asset.MIME, Bytes: asset.Bytes, SHA256: asset.Hash}, nil
}

func (p *permittedTools) materializeArtifact(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		AssetID string `json:"asset_id"`
		Source  string `json:"source_message_id"`
		TaskID  string `json:"task_id"`
	}
	if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.AssetID) == "" || len(in.Source) > 512 {
		return "", toolInputError("artifact_materialize_arguments_invalid")
	}
	materialized, err := p.MaterializeArtifactForTask(ctx, in.AssetID, in.Source, in.TaskID)
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(map[string]any{
		"asset_id": materialized.AssetID, "source_message_id": in.Source, "task_id": materialized.TaskID,
		"filename": materialized.Filename, "mime": materialized.MIME, "bytes": materialized.Bytes,
		"sha256": materialized.SHA256, "original_immutable": true, "ready": true,
		"instruction": "原件已由宿主交给本任务获准的处理器；处理器完成后只报告成品文件名，再调用 artifact_publish 登记。不要索取或猜测本机路径。",
	})
	return string(b), nil
}

func artifactOutputName(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !safeMediaFilename(value) || filepath.Base(value) != value || value == "." || value == ".." {
		return "", toolInputError("artifact_output_path_must_be_a_relative_filename")
	}
	return value, nil
}

func fileBytesAndHash(ctx context.Context, path string, limit int64) ([]byte, string, error) {
	root, err := workspacefs.EnsurePath(filepath.Dir(path))
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	name := filepath.Base(path)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() < 1 || info.Size() > limit {
		return nil, "", toolInputError("artifact_output_not_a_safe_regular_file")
	}
	f, err := workspacefs.OpenRegular(root, name)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, "", errors.New("artifact_output_changed")
	}
	h := sha256.New()
	data, err := io.ReadAll(io.LimitReader(io.TeeReader(f, h), limit+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, "", errors.New("artifact_output_read_failed")
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	return data, hex.EncodeToString(h.Sum(nil)), nil
}

func (p *permittedTools) PublishArtifactForTask(ctx context.Context, in ArtifactPublishRequest) (string, error) {
	if !p.artifactPipelineAllowed() || !p.manager.Config().Companion.Permissions.SendFile {
		return "", toolInputError("artifact_pipeline_not_authorized")
	}
	name, err := artifactOutputName(in.Path)
	if err != nil {
		return "", err
	}
	task, err := p.artifactTaskKey(in.TaskID)
	if err != nil {
		return "", err
	}
	_, output, err := p.artifactTaskPaths(task)
	if err != nil {
		return "", err
	}
	data, digest, err := fileBytesAndHash(ctx, filepath.Join(output, name), min(artifactPipelineMaxBytes, toolsLimit("file")))
	if err != nil {
		return "", err
	}
	filename := name
	if safeMediaFilename(strings.TrimSpace(in.Title)) {
		filename = strings.TrimSpace(in.Title)
	}
	typ := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename)))
	if typ == "" {
		typ = "application/octet-stream"
	}
	kind := "file"
	if strings.HasPrefix(typ, "video/") {
		kind = "video"
	}
	result, err := p.stageOutputWithAsset(ctx, plugins.Output{Text: "成品附件已准备，尚未发送。", Media: []plugins.MediaResult{{Kind: kind, Data: data, MIMEType: typ, Filename: filename}}}, &assetOriginal{Data: data, MIME: typ, Filename: filename, parentAssetID: in.parentAssetID})
	if err != nil {
		return "", err
	}
	var out map[string]any
	if json.Unmarshal([]byte(result), &out) != nil {
		return "", errors.New("artifact_publish_result_invalid")
	}
	out["task_id"], out["path"], out["sha256"], out["staged_only"] = task, name, digest, true
	out["document_memory_instruction"] = "若为文档成品，请用artifact_document_memory保存简短处理摘要、要求及原件/上一版素材编号，方便后续修改。"
	b, _ := json.Marshal(out)
	return string(b), nil
}

func (p *permittedTools) publishArtifact(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		Path   string `json:"path"`
		Title  string `json:"title"`
		TaskID string `json:"task_id"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", toolInputError("artifact_publish_arguments_invalid")
	}
	return p.PublishArtifactForTask(ctx, ArtifactPublishRequest{Path: in.Path, Title: in.Title, TaskID: in.TaskID})
}

func (p *permittedTools) callArtifact(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if !p.artifactPipelineAllowed() {
		return "", toolInputError("artifact_pipeline_not_authorized")
	}
	switch name {
	case "artifact_document_memory":
		return p.documentMemory(ctx, raw)
	case "artifact_render_document":
		return p.renderArtifactDocument(ctx, raw)
	case "artifact_view_image":
		return p.viewArtifactImage(ctx, raw)
	case "artifact_workspace":
		return p.artifactWorkspace(ctx, raw)
	case "artifact_materialize":
		return p.materializeArtifact(ctx, raw)
	case "artifact_publish":
		return p.publishArtifact(ctx, raw)
	default:
		return "", toolInputError("unknown_artifact_tool")
	}
}

func (p *permittedTools) artifactWorkspace(ctx context.Context, raw json.RawMessage) (string, error) {
	if !p.artifactPipelineAllowed() {
		return "", toolInputError("artifact_workspace_not_authorized")
	}
	var in struct {
		Asset  string `json:"asset_id"`
		Source string `json:"source_message_id"`
		Task   string `json:"task_id"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", toolInputError("artifact_workspace_arguments_invalid")
	}
	task, err := p.artifactTaskKey(in.Task)
	if err != nil {
		return "", err
	}
	input, output, err := p.artifactTaskPaths(task)
	if err != nil {
		return "", err
	}
	result := map[string]any{"task_id": task, "input_dir": input, "output_dir": output, "script_dir": filepath.Dir(output), "execution_enabled": p.manager.agent.config().Host.Mode == "full", "publish_tool": "artifact_publish", "instruction": "Write a script, execute it with server_windows_process, read stdout/stderr and exit code, inspect the generated file, then artifact_publish using the output basename. Never claim visual fidelity without rendered page inspection."}
	result["learning_dir"] = filepath.Join(p.executionContext().Conversation, "learning")
	result["learning_instruction"] = "学习写作方式等可复用知识时，自行在learning_dir下按主题创建Markdown和索引；server_write会创建所需父目录。该目录在同会话各任务间稳定。后续先server_list/search/read按需查笔记，修改现有文件用server_edit。记录来源素材编号、适用场景及可复用规律，具体姓名/证号不是通用写作规则。脚本目录保持原位置。"
	// Python's embedded runtime may lack Windows long-path manifest support.
	// Keep canonical paths for host tools; expose extended paths for script I/O.
	if runtime.GOOS == "windows" {
		result["python_paths"] = map[string]string{"input_dir": `\\?\` + input, "output_dir": `\\?\` + output, "script_dir": `\\?\` + filepath.Dir(output)}
		result["windows_path_note"] = "Use python_paths for Python file I/O and the script argv path; use canonical paths above for server_write and process cwd. Windows embedded Python may not open paths longer than 260 characters without the extended prefix."
	}
	if in.Asset != "" {
		a, e := p.MaterializeArtifactForTask(ctx, in.Asset, in.Source, in.Task)
		if e != nil {
			return "", e
		}
		result["input_path"] = a.InputPath
		result["source_sha256"] = a.SHA256
	}
	options, e := runtimeDeploymentOptions()
	if e == nil {
		result["python"] = options.Python
		scriptPath := filepath.Join(filepath.Dir(output), "generate.py")
		if runtime.GOOS == "windows" {
			scriptPath = `\\?\` + scriptPath
		}
		result["script_execution"] = map[string]any{"tool": "server_windows_process", "arguments": map[string]any{"action": "start", "path": filepath.Dir(output), "argv": []string{options.Python, "-I", scriptPath}, "request_key": "generate-" + task}, "script_io": "Use pathlib.Path(__file__).parent / 'output' inside the script; __file__ preserves the Windows extended path. Use argv rather than a shell command for Python."}

		if options.DocumentRuntimeRoot != "" {
			result["python_packages"] = filepath.Join(options.DocumentRuntimeRoot, "python-packages")
			result["fonts_dir"] = filepath.Join(options.DocumentRuntimeRoot, "fonts")
		}
	}
	if store, e := p.manager.packageStore(); e == nil {
		if installed, e := store.Installed(ctx, documentWorkshopPluginID); e == nil && installed.Enabled && !installed.Removed {
			if path, e := store.PackageDirectory(installed.Digest); e == nil {
				result["document_sdk"] = filepath.Join(path, "runtime")
			}
		}
	}
	b, err := json.Marshal(result)
	return string(b), err
}
