package station

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/localinput"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workspacefs"
)

type nativeTurn struct {
	rvc          workshopApproval
	rvcUsed      bool
	voice        workshopApproval
	voiceUsed    bool
	media        workshopApproval
	mediaUsed    bool
	tts          workshopApproval
	ttsUsed      bool
	asr          workshopApproval
	asrUsed      bool
	output       workshopApproval
	outputUsed   bool
	audio        workshopApproval
	audioUsed    bool
	document     workshopApproval
	documentUsed bool
	taskIDs      map[string]bool
	live         func() bool
	approval     projectApproval
	caller       string
	used         bool
}

func (t *localToolSet) bindNativeProject(live func() bool) {
	if t.projectTools == nil || t.access == nil || t.publicUseOnly || live == nil || t.run == nil || !t.run.Tracked {
		return
	}
	a, err := t.projectTools.readProjectApproval()
	caller := projectCaller(t.creatorApp)
	// WeChat must bind the actual inbound message and conversation policy.
	if err == nil && caller != "wechat" && a.Targets[caller] != "" {
		t.native = &nativeTurn{live: live, approval: a, caller: caller}
		t.native.media, _ = t.projectTools.readWorkshopApproval(mediaWorkshop, caller)
		t.native.rvc, _ = t.projectTools.readWorkshopApproval(rvcWorkshop, caller)
		t.native.voice, _ = t.projectTools.readWorkshopApproval(voiceWorkshop, caller)
		t.native.tts, _ = t.projectTools.readWorkshopApproval(ttsWorkshop, caller)
		t.native.asr, _ = t.projectTools.readWorkshopApproval(asrWorkshop, caller)
		t.native.document, _ = t.projectTools.readWorkshopApproval(documentWorkshop, caller)
		t.native.output, _ = t.projectTools.readWorkshopApproval(documentOutputWorkshop, caller)
		t.native.audio, _ = t.projectTools.readWorkshopApproval(audioWorkshop, caller)
	}
}

func (t *localToolSet) nativeAccess(ctx context.Context) (projecttask.Access, string, error) {
	var empty projecttask.Access
	n := t.native
	if n == nil || !n.live() || n.caller != projectCaller(t.creatorApp) || t.run == nil || !t.run.Tracked {
		return empty, "", errDirectoryDenied
	}
	grant, err := t.fileGrant(ctx)
	if err != nil {
		return empty, "", errDirectoryDenied
	}
	s := t.projectTools
	a, err := s.readProjectApproval()
	version := n.approval.Targets[n.caller]
	if err != nil || version == "" || a.Revision != n.approval.Revision || a.Build != n.approval.Build || a.Owner != n.approval.Owner || a.Targets[n.caller] != version || !slices.Equal(a.Writes[n.caller], n.approval.Writes[n.caller]) {
		return empty, "", errDirectoryDenied
	}
	owner, key := s.projectOwner()
	if owner == nil || key != a.Owner || !owner.matches(grant.FishID, grant.OwnerID) {
		return empty, "", errDirectoryDenied
	}
	build, name := s.findProjectBuild(true)
	access := s.projectAccess(a, n.caller)
	if build == nil || *build != a.Build || projectProbe(ctx, access, version) != version {
		return empty, "", errDirectoryDenied
	}
	return access, name, nil
}

func (t *localToolSet) validateNativeProject(ctx context.Context) error {
	if t.native == nil || !t.native.used {
		return nil
	}
	if t.native.mediaUsed {
		if _, e := t.workspaceMediaPackage(); e != nil {
			return e
		}
	}
	if t.native.rvcUsed {
		if _, e := t.nativeAudioPackage(rvcWorkshop); e != nil {
			return e
		}
	}
	if t.native.voiceUsed {
		if _, e := t.nativeAudioPackage(voiceWorkshop); e != nil {
			return e
		}
	}
	if t.native.ttsUsed {
		if _, e := t.nativeAudioPackage(ttsWorkshop); e != nil {
			return e
		}
	}
	if t.native.asrUsed {
		if _, err := t.nativeAudioPackage(asrWorkshop); err != nil {
			return err
		}
	}
	if t.native.outputUsed {
		if _, err := t.workshopPackage(documentOutputWorkshop, true); err != nil {
			return err
		}
	}
	if t.native.audioUsed {
		if _, err := t.workshopPackage(audioWorkshop, true); err != nil {
			return err
		}
	}
	if t.native.documentUsed {
		if _, err := t.workshopPackage(documentWorkshop, true); err != nil {
			return err
		}
	}
	for id := range t.native.taskIDs {
		if !t.projectTaskVisible(ctx, id) {
			return errDirectoryDenied
		}
	}
	_, _, err := t.nativeAccess(ctx)
	return err
}

func (t *localToolSet) previewGrants() []string {
	if !t.nativeWritable() {
		return nil
	}
	rights := t.native.approval.Writes[t.native.caller]
	if slices.Contains(rights, "delete_directory") || slices.Contains(rights, "permanent_file") || slices.Contains(rights, "permanent_directory") {
		return rights
	}
	return nil
}

func (t *localToolSet) copyPreviewGrants() []string {
	if t.nativeWritable() {
		rights := t.native.approval.Writes[t.native.caller]
		if projectTransferTree(rights) || t.nativeRunAllowed() {
			return rights
		}
	}
	return nil
}

func (t *localToolSet) projectPaused() bool {
	if t.projectTools == nil || t.projectTools.options.CatalogDirectory == "" {
		return false
	}
	path, err := filepath.Abs(t.projectTools.options.CatalogDirectory)
	if err != nil {
		return true
	}
	root, err := workspacefs.OpenPath(path)
	if err != nil {
		return true
	}
	defer root.Close()
	refs, err := componentrefs.Load(root)
	return err != nil || refs[projecttask.ID].Disabled
}

func (t *localToolSet) nativeProjectTools(ctx context.Context) []mcptools.Tool {
	if _, _, err := t.nativeAccess(ctx); err != nil {
		return nil
	}
	tools := t.nativeChangeTools()
	if t.inspectOnly || t.projectPaused() {
		return tools
	}
	if _, e := t.workspaceMediaPackage(); e == nil {
		tools = append(tools, mediabridge.Tool(t.native.media.Media))
	}
	if _, e := t.nativeAudioPackage(rvcWorkshop); e == nil {
		a := t.native.rvc.RVC
		if a.Confirm(a.Tool, t.projectTools.audioResourceRoot(t.native.caller), true, false) == nil {
			tools = append(tools, rvcbridge.Tool(a))
		}
	}
	if _, e := t.nativeAudioPackage(voiceWorkshop); e == nil {
		if tool := voicebridge.Tool(t.native.voice.Voice, t.projectTools.audioResourceRoot(t.native.caller)); tool.Name != "" {
			tools = append(tools, tool)
		}
	}
	if _, e := t.nativeAudioPackage(ttsWorkshop); e == nil {
		tools = append(tools, asrbridge.SpeechTool())
	}
	if _, err := t.nativeAudioPackage(asrWorkshop); err == nil {
		tools = append(tools, asrbridge.Tool())
	}
	if p, err := t.workshopPackage(documentOutputWorkshop, false); err == nil {
		tools = append(tools, workspaceDocumentOutputTool(p))
	}
	if _, err := t.workshopPackage(audioWorkshop, false); err == nil {
		tools = append(tools, audiobridge.Tool())
	}
	if p, err := t.workshopPackage(documentWorkshop, false); err == nil {
		tools = append(tools, workspaceDocumentTool(p))
	}
	ops := projectQueries
	fields, info := "", ""
	if rights := t.previewGrants(); rights != nil {
		ops = append(slices.Clone(ops), "server_delete_preview")
		info = "server_delete_preview 只读预览。路径相对 projects，须明确 recursive。用 limit 分页，核对完整 manifest 后沿用 expected_sha256 和返回的 directory，目标变化时从头核对。"
		if slices.Contains(rights, "delete_directory") {
			info += "同卷目录可恢复删除预览只传 path、recursive 和分页参数。"
		}
		if slices.Contains(rights, "permanent_file") || slices.Contains(rights, "permanent_directory") {
			fields += `,"permanent":{"type":"boolean","enum":[true]}`
			info += "永久删除不可恢复，预览传 permanent=true，记录 confirmation。"
			if slices.Contains(rights, "permanent_file") {
				fields += `,"file":{"type":"boolean"}`
				info += "普通文件须 file=true、recursive=false。"
			}
			if slices.Contains(rights, "permanent_directory") {
				info += "目录省略 file。"
				if !slices.Contains(rights, "permanent_recursive") {
					info += "永久删除仅允许空目录。"
				}
			}
			if slices.Contains(rights, "delete_directory") && !slices.Contains(rights, "recursive") {
				info += "回收只允许空目录。"
			}
		}
	}
	copyRights := t.copyPreviewGrants()
	if copyRights != nil {
		ops = append(slices.Clone(ops), "server_copy_preview")
		info += "server_copy_preview 预览复制、移动和重命名所需目录清单。传 path、recursive，按 limit 分页，变化后重新预览。"
		if !slices.Contains(copyRights, "recursive") {
			info += "仅可预览空目录。"
		}
	}
	if rights := t.previewGrants(); rights != nil || copyRights != nil {
		if slices.Contains(rights, "recursive") || slices.Contains(rights, "permanent_recursive") || slices.Contains(copyRights, "recursive") {
			fields += `,"recursive":{"type":"boolean"}`
		} else {
			fields += `,"recursive":{"type":"boolean","enum":[false]}`
		}
	}
	if t.nativeRunAllowed() {
		ops = append(slices.Clone(ops), projecttask.ProcessRead)
		info += "运行前用 server_copy_preview 预览项目子目录，传 recursive=true。server_process_read 按 process_task（原任务号）和 stream（stdout 或 stderr）读取原隔离进程输出，可指定字节 offset、length、page_bytes 和 encoding。"
		fields += `,"process_task":{"type":"string"},"stream":{"type":"string","enum":["stdout","stderr"]}`
	}
	names, _ := json.Marshal(ops)
	return append(tools, mcptools.NewTool(nativeQueryName,
		"独立项目开发工具，只读当前会话的 projects，路径相对该目录，根为 .。server_status 查询授权。server_list 列目录。server_read 按字节 offset、length 和 page_bytes 读取，可选 include_sha256。server_search 按 mode=name 或 content 搜索 content，可用 exclude_dirs、max_files。编码 utf8 或 base64。分页把 continuation 作为下一次 parameters。禁止指定家目录、应用、会话或其他资源。"+info,
		`{"type":"object","additionalProperties":false,"required":["operation","parameters"],"properties":{"operation":{"type":"string","enum":`+string(names)+`},"parameters":{"type":"object","additionalProperties":false,"properties":{"path":{"type":"string"},"offset":{"type":"integer","minimum":0},"length":{"type":"integer","minimum":0},"page_bytes":{"type":"integer","minimum":1},"include_sha256":{"type":"boolean"},"resource_version":{"type":"string"},"encoding":{"type":"string","enum":["utf8","base64"]},"mode":{"type":"string","enum":["name","content"]},"content":{"type":"string"},"exclude_dirs":{"type":"array","items":{"type":"string"}},"max_files":{"type":"integer","minimum":1},"limit":{"type":"integer","minimum":1},"cursor":{"type":"string"}`+fields+`}}}}`))
}

func (t *localToolSet) callNativeProject(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Operation  string          `json:"operation"`
		Parameters json.RawMessage `json:"parameters"`
	}
	if t.inspectOnly || tooltask.Decode(raw, &args) != nil || !bytes.HasPrefix(bytes.TrimSpace(args.Parameters), []byte("{")) {
		return "", tooltask.ErrInvalid
	}
	if args.Operation == projecttask.ProcessRead {
		var p struct {
			Task string `json:"process_task"`
		}
		if !t.nativeRunAllowed() || !t.processAvailable(ctx) || json.Unmarshal(args.Parameters, &p) != nil || !t.trackProjectTask(ctx, p.Task) {
			return "", errDirectoryDenied
		}
	} else if args.Operation == "server_copy_preview" {
		var p struct {
			Path      string `json:"path"`
			Recursive *bool  `json:"recursive"`
			Limit     *int   `json:"limit,omitempty"`
			Cursor    string `json:"cursor,omitempty"`
		}
		rights := t.copyPreviewGrants()
		if rights == nil || tooltask.Decode(args.Parameters, &p) != nil || p.Recursive == nil || *p.Recursive && !slices.Contains(rights, "recursive") {
			return "", errDirectoryDenied
		}
	} else if args.Operation == "server_delete_preview" {
		var p struct {
			Path      string          `json:"path"`
			Recursive *bool           `json:"recursive"`
			Permanent json.RawMessage `json:"permanent"`
			File      json.RawMessage `json:"file"`
			Limit     *int            `json:"limit,omitempty"`
			Cursor    string          `json:"cursor,omitempty"`
		}
		rights := t.previewGrants()
		if rights == nil || tooltask.Decode(args.Parameters, &p) != nil || p.Recursive == nil {
			return "", errDirectoryDenied
		}
		if p.Permanent != nil {
			if string(p.Permanent) != "true" || p.File != nil && string(p.File) != "true" && string(p.File) != "false" || !permitsPurge(rights, string(p.File) == "true", *p.Recursive) {
				return "", errDirectoryDenied
			}
		} else if p.File != nil || !slices.Contains(rights, "delete_directory") || *p.Recursive && !slices.Contains(rights, "recursive") {
			return "", errDirectoryDenied
		}
	} else if !slices.Contains(projectQueries, args.Operation) {
		return "", tooltask.ErrInvalid
	}
	access, name, err := t.nativeAccess(ctx)
	if err != nil {
		return "", err
	}
	n := t.native
	req := tooltask.Request{Protocol: tooltask.Protocol, Caller: access.Caller, Tool: projecttask.ID, Action: "query", TaskID: rand.Text(), Operation: args.Operation, Parameters: args.Parameters}
	if req.Operation != "server_status" {
		req.Resources = []string{"projects"}
	}
	data, err := t.invokeProject(ctx, access, name, req)
	if err != nil {
		return "", err
	}
	verified, err := verifyProjectQuery(ctx, access, req, n.approval.Targets[n.caller], strings.ToLower(n.approval.Build.Binary), data)
	if err != nil {
		return "", err
	}
	n.used = true
	if err = t.ValidateGenerationSources(ctx); err != nil {
		return "", err
	}
	return verified, nil
}

func (t *localToolSet) invokeProject(ctx context.Context, access projecttask.Access, name string, req tooltask.Request) ([]byte, error) {
	n := t.native
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, tooltask.ErrInvalid
	}
	exe, err := filepath.Abs(name)
	if err != nil {
		return nil, errDirectoryDenied
	}
	program, err := localinput.Open(exe)
	if err != nil {
		return nil, errDirectoryDenied
	}
	defer program.Close()
	h := sha256.New()
	if _, err = io.Copy(h, program); err != nil || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), n.approval.Build.Binary) {
		return nil, errDirectoryDenied
	}
	version := n.approval.Targets[n.caller]
	cmd := exec.CommandContext(ctx, exe, "--caller", n.caller, "--session", access.Session, "--state", access.State, "--authorization-version", version)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH="}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	// Scanning the package and hashing the binary may take time. Recheck
	// the live login and approval immediately before starting the child.
	current, err := t.projectTools.readProjectApproval()
	if err != nil || current.Revision != n.approval.Revision || !n.live() || !t.currentDirectoryCaller(ctx) {
		return nil, errDirectoryDenied
	}
	if req.Action != "status" && req.Action != "cancel" && t.projectPaused() {
		return nil, errDirectoryDenied
	}
	if req.Action == "submit" || req.Action == "cancel" || req.Action == "recover" {
		cmd.Args = append(cmd.Args, "--station-commit")
		return t.guardedProjectOutput(ctx, cmd, req, payload)
	}
	cmd.Stdin = bytes.NewReader(payload)
	data, err := cmd.Output()
	if err != nil {
		return nil, errors.New("独立项目工具未正常返回")
	}
	return data, nil
}

// Only return bytes reconstructed by the host. Unverified stdout (including
// extra fields and any output from a changed file) must not reach the model.
func verifyProjectQuery(ctx context.Context, access projecttask.Access, req tooltask.Request, version, binary string, data []byte) (string, error) {
	actual := access.QueryBinary(ctx, req, version, binary)
	expected, err := json.Marshal(actual)
	if err != nil || !bytes.Equal(bytes.TrimSpace(data), expected) || ctx.Err() != nil {
		return "", errors.New("项目查询回执与当前目录不符，请重新查询")
	}
	return string(expected), nil
}
