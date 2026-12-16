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
	"path/filepath"
	"runtime"
	"strings"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/documentmemory"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/plugins"
	"wechat-bot/internal/workspacefs"
)

const artifactPipelineMaxBytes int64 = 512 << 20

// ArtifactMaterialized is the only filesystem hand-off from retained chat
// material to a processor.  Paths are task-scoped and minted by the host.
type ArtifactMaterialized struct {
	sourceID  string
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
	validate      func([]byte) error
	parentAssetID string
	Path          string
	Title         string
	TaskID        string
}

func (p *permittedTools) artifactTools() []mcptools.Tool {
	if !p.artifactTaskAllowed() {
		return nil
	}
	tools := []mcptools.Tool{agentTool("artifact_materialize", "把本会话已收到的 asset_id 准备给当前任务的文档处理器；来源可从 wechat_file_read 或 media_recent 获取。", `{"type":"object","properties":{"asset_id":{"type":"string","minLength":1,"maxLength":128},"source_message_id":{"type":"string","maxLength":512},"task_id":{"type":"string","maxLength":256}},"required":["asset_id"],"additionalProperties":false}`)}
	if p.manager.Config().Companion.Permissions.Remember {
		tools = append(tools, documentmemory.Tool("artifact_document_memory"))
	}
	if p.artifactPipelineAllowed() {
		tools = append(tools, agentTool("artifact_render_document", "用本机 WPS 渲染生成的 DOCX，返回 PDF、指定页图像及页数，供版式检查；默认第 1 页。", `{"type":"object","properties":{"asset_id":{"type":"string"},"page":{"type":"integer","minimum":1}},"required":["asset_id"],"additionalProperties":false}`))
		tools = append(tools, agentTool("artifact_workspace", "创建本任务文档脚本目录，返回输入/输出目录及可复用笔记目录。按当前授权提供 Python、文档 SDK 与依赖路径。可按 asset_id 带入附件；用 server_write 编写、server_windows_process 执行，完成后 artifact_publish 登记输出。", `{"type":"object","properties":{"asset_id":{"type":"string"},"source_message_id":{"type":"string"},"task_id":{"type":"string"}},"additionalProperties":false}`))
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
	if current, err := p.artifactTaskKey(""); err != nil || task != current || !p.artifactTaskAllowed() {
		return "", "", toolInputError("artifact_task_not_authorized")
	}
	// Never place private scripts or unfinished results below the writable
	// conversation mount. The opaque key already binds account and thread.
	base := filepath.Join(p.executionContext().Private, "tasks", task)
	in, out := filepath.Join(base, "input"), filepath.Join(base, "output")
	if err := ensureManaged(in, out); err != nil {
		return "", "", err
	}
	return in, out, nil
}

func (p *permittedTools) artifactAsset(id, sourceID string) (mediaAsset, error) {
	p.manager.assetMu.Lock()
	items, err := p.manager.loadAssets()
	p.manager.assetMu.Unlock()
	if err != nil {
		return mediaAsset{}, err
	}
	for _, a := range items {
		if a.ID == id && p.artifactVisible(a, sourceID, items) {
			return a, nil
		}
	}
	return mediaAsset{}, toolInputError("artifact_not_in_current_conversation")
}

func (p *permittedTools) artifactVisible(a mediaAsset, sourceID string, items []mediaAsset) bool {
	return a.Account == p.trace.Account && a.Scope == assetScope(p.trace) && len(a.Hash) == sha256.Size*2 &&
		p.artifactSourceAllowed(a, sourceID) && p.songAccessible(context.Background(), a, items, true)
}

func taskInputName(asset mediaAsset) string {
	ext := filepath.Ext(asset.Filename)
	if len(ext) > 12 {
		ext = ".bin"
	}
	return asset.Hash[:12] + ext
}

// The old conversation mount is writable. Use it only to locate candidates.
// Recreate inputs from retained originals, never migrate scripts or outputs.
func (p *permittedTools) recoverDocumentInputs(ctx context.Context, task string) ([]ArtifactMaterialized, error) {
	if p.trace.TaskID == "" {
		return nil, nil
	}
	if err := p.checkArtifactTask(ctx, task); err != nil {
		return nil, err
	}
	old := filepath.Join(p.executionContext().Conversation, "tasks", task, "input")
	root, err := workspacefs.OpenPath(old)
	if err != nil {
		return nil, nil
	}
	defer root.Close()
	p.manager.assetMu.Lock()
	items, err := p.manager.loadAssets()
	p.manager.assetMu.Unlock()
	if err != nil {
		return nil, err
	}
	var restored []ArtifactMaterialized
	for _, a := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.Account != p.trace.Account || a.Scope != assetScope(p.trace) || len(a.Hash) != 64 || !safeMediaFilename(a.Filename) || a.Bytes < 1 || a.Bytes > artifactPipelineMaxBytes {
			continue
		}
		source := ""
		match := func(r assetRequest) {
			if r.TaskID == p.trace.TaskID && r.RequesterID == p.trace.Sender && !r.SentFile && r.TraceID != "" {
				source = r.TraceID
			}
		}
		if a.FirstRequest != nil {
			match(*a.FirstRequest)
		}
		for _, r := range a.Requests {
			match(r)
		}
		if source == "" || !p.artifactVisible(a, source, items) {
			continue
		}
		name := taskInputName(a)
		st, e := root.Lstat(name)
		if e != nil || !st.Mode().IsRegular() || st.Size() != a.Bytes {
			continue
		}
		candidate := ArtifactMaterialized{sourceID: source, AssetID: a.ID, TaskID: task, InputPath: filepath.Join(old, name), Filename: a.Filename, MIME: a.MIME, Bytes: a.Bytes, SHA256: a.Hash}
		if p.checkArtifactInput(ctx, candidate) != nil {
			continue
		}
		copy, e := p.MaterializeArtifactForTask(ctx, a.ID, source, task)
		if e != nil {
			return nil, e
		}
		restored = append(restored, copy)
	}
	return restored, ctx.Err()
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
	if err := p.checkArtifactTask(ctx, task); err != nil {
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
	name := taskInputName(asset)
	a := ArtifactMaterialized{sourceID: sourceMessageID, AssetID: asset.ID, TaskID: task, InputPath: filepath.Join(input, name), OutputDir: output, Filename: asset.Filename, MIME: asset.MIME, Bytes: asset.Bytes, SHA256: asset.Hash}
	check := func() error {
		if err := checkOutputAuthority(ctx); err != nil {
			return err
		}
		return p.checkArtifactSource(ctx, a)
	}
	if err = publishVerifiedStreamChecked(root, name, &uploadContextReader{ctx: ctx, reader: src}, asset.Bytes, asset.Hash, check); err != nil {
		return zero, err
	}
	// The reuse path skips publication. Check the existing copy as well.
	if err = checkOutputAuthority(ctx); err != nil {
		return zero, err
	}
	if err = p.checkArtifactInput(ctx, a); err != nil {
		return zero, err
	}
	return a, nil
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
	f, err := openArtifactFile(path, limit)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	h := sha256.New()
	data, err := io.ReadAll(io.LimitReader(io.TeeReader(&uploadContextReader{ctx: ctx, reader: f}, h), limit+1))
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
	if err := p.checkArtifactTask(ctx, task); err != nil {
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
	if in.validate != nil {
		if err := in.validate(data); err != nil {
			return "", err
		}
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
	parent := ctx
	ctx = withOutputAuthority(ctx, func(call context.Context) error {
		if err := checkOutputAuthority(parent); err != nil {
			return err
		}
		if err := p.checkArtifactTask(call, task); err != nil {
			return err
		}
		permissions := p.manager.Config().Companion.Permissions
		if !permissions.SendFile || !companion.MediaPermitted(permissions, kind) {
			return toolInputError("artifact_pipeline_not_authorized")
		}
		return nil
	})
	result, err := p.stageOutputWithAsset(ctx, plugins.Output{Text: "成品附件已准备，尚未发送。", Media: []plugins.MediaResult{{Kind: kind, Data: data, MIMEType: typ, Filename: filename}}}, &assetOriginal{Data: data, MIME: typ, Filename: filename, parentAssetID: in.parentAssetID})
	if err != nil {
		return "", err
	}
	var out map[string]any
	if json.Unmarshal([]byte(result), &out) != nil {
		return "", errors.New("artifact_publish_result_invalid")
	}
	out["task_id"], out["path"], out["sha256"], out["staged_only"] = task, name, digest, true
	if p.manager.Config().Companion.Permissions.Remember {
		out["document_memory_instruction"] = "若为文档成品，请用artifact_document_memory保存简短处理摘要、要求及原件/上一版素材编号，方便后续修改。"
	}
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
	if !p.artifactTaskAllowed() || ctx.Err() != nil {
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
	result := map[string]any{"task_id": task, "input_dir": input, "output_dir": output, "script_dir": filepath.Dir(output), "execution_enabled": false, "publish_tool": "artifact_publish", "instruction": "Write a script, execute it with server_windows_process, read stdout/stderr and exit code, inspect the generated file, then artifact_publish using the output basename. Never claim visual fidelity without rendered page inspection."}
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
	} else {
		recovered, e := p.recoverDocumentInputs(ctx, task)
		if e != nil {
			return "", e
		}
		if len(recovered) > 0 {
			var inputs []map[string]string
			for _, item := range recovered {
				if e = p.checkArtifactInput(ctx, item); e != nil {
					return "", e
				}
				inputs = append(inputs, map[string]string{"artifact_id": item.AssetID, "name": filepath.Base(item.InputPath), "sha256": item.SHA256})
			}
			result["recovered_inputs"] = inputs
			result["recovery_note"] = "已从原件恢复当前任务的输入。旧脚本和成品未导入，请重新生成并审核。"
		}
	}
	python := p.scriptPython(ctx)
	mounts := p.documentScriptMounts(ctx, true)
	if python != "" {
		result["execution_enabled"] = true
		result["python"] = python
		scriptPath := filepath.Join(filepath.Dir(output), "generate.py")
		if runtime.GOOS == "windows" {
			scriptPath = `\\?\` + scriptPath
		}
		result["script_execution"] = map[string]any{"tool": "server_windows_process", "arguments": map[string]any{"action": "start", "path": filepath.Dir(output), "argv": []string{python, "-I", "-B", scriptPath}, "request_key": "generate-" + task}, "script_io": "Use pathlib.Path(__file__).parent / 'output' inside the script; __file__ preserves the Windows extended path. Use argv rather than a shell command for Python."}

	} else {
		result["instruction"] = "当前任务目录可用。脚本执行需要已授权的项目开发工具、Windows 执行器和 Python。请检查 server_status 和 server_tools。"
	}
	if mounts.SDK != "" {
		result["document_sdk"] = mounts.SDK
	}
	if mounts.Packages != "" {
		result["python_packages"] = mounts.Packages
	}
	if mounts.Fonts != "" {
		result["fonts_dir"] = mounts.Fonts
	}
	if err := p.checkArtifactTask(ctx, task); err != nil {
		return "", err
	}
	b, err := json.Marshal(result)
	return string(b), err
}
