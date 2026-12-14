package station

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

func (t *localToolSet) nativeWritable() bool {
	n := t.native
	if n == nil || len(n.approval.Writes[n.caller]) == 0 {
		return false
	}
	for _, op := range n.approval.Writes[n.caller] {
		if !n.approval.Build.permits(op) {
			return false
		}
	}
	return true
}

func projectTransferTree(grants []string) bool {
	return slices.Contains(grants, "copy_directory") || slices.Contains(grants, "move_directory") || slices.Contains(grants, "rename_directory")
}

func isProjectTransfer(op string) bool {
	return op == "server_copy" || op == "server_move" || op == "server_rename"
}

// Approval names separate files, directories and recursion. The tool
// protocol uses the same operation name with distinct parameter shapes.
func projectChangeOps(grants []string) []string {
	var ops []string
	for _, op := range grants {
		switch op {
		case "recursive", "permanent_recursive":
			continue
		case "delete_directory", "permanent_file", "permanent_directory":
			op = "server_delete"
		case "copy_directory", "move_directory", "rename_directory":
			op = "server_" + strings.TrimSuffix(op, "_directory")
		case "restore_directory":
			op = "server_restore"
		}
		if !slices.Contains(ops, op) {
			ops = append(ops, op)
		}
	}
	return ops
}

func permitsPurge(grants []string, file, recursive bool) bool {
	if file {
		return !recursive && slices.Contains(grants, "permanent_file")
	}
	return slices.Contains(grants, "permanent_directory") && (!recursive || slices.Contains(grants, "permanent_recursive"))
}

func permitsProjectChange(grants []string, op string, params json.RawMessage) bool {
	if !slices.Contains(projectChangeOps(grants), op) {
		return false
	}
	if op != "server_delete" && op != "server_restore" && !isProjectTransfer(op) {
		return true
	}
	// A pending receipt has no effective parameters yet.
	if len(params) == 0 {
		return true
	}
	var p struct {
		Permanent bool `json:"permanent"`
		Directory *struct {
			Recursive bool `json:"recursive"`
		} `json:"directory"`
	}
	if json.Unmarshal(params, &p) != nil {
		return false
	}
	if p.Permanent {
		return op == "server_delete" && permitsPurge(grants, p.Directory == nil, p.Directory != nil && p.Directory.Recursive)
	}
	if p.Directory == nil {
		return slices.Contains(grants, op)
	}
	return slices.Contains(grants, strings.TrimPrefix(op, "server_")+"_directory") && (!p.Directory.Recursive || slices.Contains(grants, "recursive"))
}

func (t *localToolSet) nativeRunAllowed() bool {
	if t.inspectOnly || t.process == nil || !t.nativeWritable() || t.native.caller != "station" || t.creatorApp != "" || !t.grants.Process || !t.grants.Files {
		return false
	}
	ops := t.native.approval.Writes["station"]
	return slices.Contains(ops, projecttask.ProcessRun) && slices.Contains(ops, "recursive")
}

func (t *localToolSet) nativeChangeTools() []mcptools.Tool {
	if !t.nativeWritable() {
		return nil
	}
	allowed := t.native.approval.Writes[t.native.caller]
	operations := slices.DeleteFunc(projectChangeOps(allowed), func(op string) bool { return op == projecttask.ProcessRun })
	actions := []string{"status"}
	var copyFields string
	description := "按 task_id 查询当前入口和批准版本下的原任务。隔离进程仅可查询与取消，不可恢复重跑。默认 status 只返回历史回执，当前文件请另行读取。"
	if t.canControlProject() {
		actions = append(actions, "cancel")
		description += " cancel 请求取消在途任务，须继续查询直至确认，已完成的操作不会撤回。"
		if len(operations) > 0 && !t.inspectOnly && !t.projectPaused() {
			actions = append(actions, "recover")
			if slices.Contains(operations, "server_copy") {
				actions = append(actions, "probe_copy", "continue_copy", "abort_copy")
				description += " 分段复制可直接传最近一次 partial 的 task_id。continue_copy 按原位置继续一批，保存返回的新 task_id。probe_copy 仅核对当前进度，若已有更新则用返回的 continuation 通过 project_workspace_change 接续。abort_copy 放弃该位置的暂存，不删除原件。"
				if slices.Contains(allowed, "server_copy") {
					copyFields += `,"page_bytes":{"type":"integer","minimum":1}`
					description += " 继续复制文件时可传 page_bytes。"
				}
				if slices.Contains(allowed, "copy_directory") {
					copyFields += `,"page_entries":{"type":"integer","minimum":1}`
					description += " 继续复制目录时可传 page_entries。"
				}
			}
			description += " 仅在原工具进程已退出且状态仍不明时，用 recover 核对原操作是否提交。可能恢复原件或核实已提交的结果，不会重新删除。无法核实时保留现场，禁止重复提交。"
		}
	}
	enum, _ := json.Marshal(actions)
	tools := []mcptools.Tool{mcptools.NewTool(nativeTaskName, description, `{"type":"object","additionalProperties":false,"required":["task_id"],"properties":{"task_id":{"type":"string"},"action":{"type":"string","enum":`+string(enum)+`}`+copyFields+`}}`)}
	if t.inspectOnly || t.projectPaused() {
		return tools
	}
	if t.nativeRunAllowed() {
		tools = append(tools, mcptools.NewTool(nativeRunName,
			"在当前 projects 子目录的临时隔离副本中运行 .py 或 .exe。先用 project_workspace_query 的 server_copy_preview 和 recursive=true 逐页核对，沿用 source、directory、resource_version、expected_sha256。program 相对副本根，args 按参数逐个传入，timeout_seconds 默认 60 秒。不会回写源项目。保存 task_id，用 server_process_read 分页读取 stdout 或 stderr。结果未确认时先查原任务，禁止自动重跑。",
			`{"type":"object","additionalProperties":false,"required":["source","directory","resource_version","expected_sha256","program"],"properties":{"source":{"type":"string"},"directory":{"type":"object","additionalProperties":false,"required":["recursive","entries"],"properties":{"recursive":{"type":"boolean","enum":[true]},"entries":{"type":"integer","minimum":2}}},"resource_version":{"type":"string"},"expected_sha256":{"type":"string"},"program":{"type":"string"},"args":{"type":"array","items":{"type":"string"}},"timeout_seconds":{"type":"integer","minimum":1}}}`))
	}
	if len(operations) == 0 {
		return tools
	}
	ops, _ := json.Marshal(operations)
	info := "独立项目开发工具，路径相对当前入口的 projects。只允许 operation 枚举中的操作。"
	fields := `"path":{"type":"string"}`
	if slices.Contains(allowed, "server_mkdir") {
		info += "server_mkdir 建目录，parents 可建父目录。"
		fields += `,"parents":{"type":"boolean"}`
	}
	if slices.Contains(allowed, "server_write") {
		info += "server_write 仅新建。"
	}
	if slices.Contains(allowed, "server_edit") {
		info += "server_edit 必须提供原文件完整 expected_sha256，可按字节指定 offset 和 length 替换，默认替换到末尾。"
		fields += `,"offset":{"type":"integer","minimum":0},"length":{"type":"integer","minimum":0}`
	}
	if slices.Contains(allowed, "server_write") || slices.Contains(allowed, "server_edit") {
		info += "新建或编辑的 content 可用 utf8 或 base64。分段写入时 upload 描述替换内容的总字节和完整摘要，沿用同一 id，按回执的偏移和前缀摘要续写。probe 查询或 abort 放弃时 content 传空串。"
		fields += `,"content":{"type":"string"},"encoding":{"type":"string","enum":["utf8","base64"]},"upload":{"type":"object","additionalProperties":false,"required":["id","total_bytes","sha256","offset"],"properties":{"id":{"type":"string"},"total_bytes":{"type":"integer","minimum":1},"sha256":{"type":"string"},"offset":{"type":"integer","minimum":0},"prefix_sha256":{"type":"string"},"probe":{"type":"boolean"},"abort":{"type":"boolean"}}}`
	}
	transfer := slices.ContainsFunc(operations, isProjectTransfer)
	if transfer {
		info += "复制、移动和重命名只在本入口 projects 内进行。source 为来源，path 为含名称的目标，父目录须已存在，禁止覆盖。"
		fields += `,"source":{"type":"string"},"resource_version":{"type":"string"}`
		for _, op := range operations {
			if !isProjectTransfer(op) {
				continue
			}
			kind := "目录"
			if slices.Contains(allowed, op) {
				kind = "普通文件"
				if slices.Contains(allowed, strings.TrimPrefix(op, "server_")+"_directory") {
					kind += "和目录"
				}
			}
			info += op + map[string]string{"server_copy": " 复制", "server_move": " 跨父目录移动", "server_rename": " 在同一父目录重命名"}[op] + kind + "。"
		}
		info += "普通文件先用 server_read，length=0、include_sha256=true，将 file_sha256 填入 expected_sha256，并沿用 resource_version。"
		if projectTransferTree(allowed) {
			info += "目录先用 server_copy_preview 逐页核对，沿用 source、directory、expected_sha256 和 resource_version。"
			if !slices.Contains(allowed, "recursive") {
				info += "复制、移动和改名只允许空目录。"
			}
		}
		if slices.Contains(allowed, "server_copy") {
			info += "复制文件可用 transfer 分段，total_bytes 填 file_bytes，page_bytes 控制每批字节。"
			fields += `,"transfer":{"type":"object","additionalProperties":false,"required":["id","total_bytes"],"properties":{"id":{"type":"string"},"total_bytes":{"type":"integer","minimum":0},"page_bytes":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0},"prefix_sha256":{"type":"string"},"probe":{"type":"boolean"},"abort":{"type":"boolean"}}}`
		}
		if slices.Contains(allowed, "copy_directory") {
			info += "复制目录可用 batch 分批，page_entries 控制每批项数。"
			fields += `,"batch":{"type":"object","additionalProperties":false,"required":["id"],"properties":{"id":{"type":"string"},"page_entries":{"type":"integer","minimum":1},"offset":{"type":"integer","minimum":0},"prefix_sha256":{"type":"string"},"probe":{"type":"boolean"},"abort":{"type":"boolean"}}}`
		}
		if slices.Contains(operations, "server_copy") {
			info += "分批复制使用唯一 id。partial 时用完整 continuation 替换 parameters 继续，probe 查询进度，abort 放弃。"
		}
	}
	if slices.Contains(allowed, "server_delete") {
		info += "server_delete 删除单个普通文件时指定 path 和原文件完整 expected_sha256。"
	}
	if slices.Contains(allowed, "delete_directory") {
		info += "server_delete 删除目录时必须先用 server_delete_preview 分页核对清单，沿用 path、directory 和 expected_sha256。"
	}
	if slices.Contains(allowed, "server_delete") || slices.Contains(allowed, "delete_directory") {
		info += "可恢复删除时省略永久删除参数。保存成功回执的 task_id 和有效参数。"
	}
	purgeTree := slices.Contains(allowed, "permanent_directory")
	purgeFile := slices.Contains(allowed, "permanent_file")
	if purgeTree || purgeFile {
		kind := "普通文件"
		if purgeTree {
			kind = "目录"
			if purgeFile {
				kind = "普通文件或目录"
			}
		}
		info += "仅在用户明确要求永久删除时才可用 server_delete 永久删除" + kind + "。无法恢复。先用 server_delete_preview 逐页核对完整清单，沿用 path、expected_sha256、permanent=true、confirmation，目录还要沿用 directory。部分完成只按 manifest 报告已移除项，剩余项须重新预览并确认，禁止直接重试。"
		if purgeTree && !slices.Contains(allowed, "permanent_recursive") {
			info += "永久删除目录仅限空目录。"
		}
		fields += `,"permanent":{"type":"boolean","enum":[true]},"confirmation":{"type":"string","pattern":"^[0-9a-f]{64}$"}`
	}
	if slices.Contains(allowed, "server_restore") {
		info += "server_restore 可原位恢复普通文件。"
	}
	if slices.Contains(allowed, "restore_directory") {
		info += "server_restore 可原位恢复目录，须沿用原删除回执中的 directory。"
	}
	if slices.Contains(operations, "server_restore") {
		info += "恢复必须在同一入口、同一次批准下进行。restore_id 填原删除任务的 task_id，path 与 expected_sha256 沿用原值。禁止覆盖同名文件。"
		fields += `,"restore_id":{"type":"string","pattern":"^[0-9a-f]{64}$"}`
	}
	if purgeTree || projectTransferTree(allowed) || slices.Contains(allowed, "delete_directory") || slices.Contains(allowed, "restore_directory") {
		recursive := `{"type":"boolean","enum":[false]}`
		if slices.Contains(allowed, "recursive") || slices.Contains(allowed, "permanent_recursive") {
			if !slices.Contains(allowed, "recursive") && (slices.Contains(allowed, "delete_directory") || slices.Contains(allowed, "restore_directory")) {
				info += "可恢复删除和恢复仅限空目录。"
			}
			recursive = `{"type":"boolean"}`
			info += "非空目录须显式选择 recursive=true。"
		} else {
			info += "仅限空目录，recursive=false。"
		}
		fields += `,"directory":{"type":"object","additionalProperties":false,"required":["recursive","entries"],"properties":{"recursive":` + recursive + `,"entries":{"type":"integer","minimum":1}}}`
	}
	if transfer || slices.Contains(operations, "server_edit") || slices.Contains(operations, "server_delete") || slices.Contains(operations, "server_restore") {
		fields += `,"expected_sha256":{"type":"string"}`
	}
	info += "重复请求按任务号去重，未确认结果请先查询。"
	return append(tools, mcptools.NewTool(nativeChangeName, info, `{"type":"object","additionalProperties":false,"required":["operation","parameters"],"properties":{"operation":{"type":"string","enum":`+string(ops)+`},"parameters":{"type":"object","additionalProperties":false,"required":["path"],"properties":{`+fields+`}}}}`))
}

// A restore depends on a second original request. Bind its source to the
// same turn so clearing it during staging also prevents publication.
func (t *localToolSet) trackProjectTask(ctx context.Context, id string) bool {
	if len(id) != 64 || !t.projectTaskVisible(ctx, id) {
		return false
	}
	if t.native.taskIDs == nil {
		t.native.taskIDs = map[string]bool{}
	}
	t.native.taskIDs[id] = true
	t.native.used = true
	return true
}

func (t *localToolSet) trackRestore(ctx context.Context, raw json.RawMessage) bool {
	var p struct {
		ID string `json:"restore_id"`
	}
	return json.Unmarshal(raw, &p) == nil && t.trackProjectTask(ctx, p.ID)
}

func (t *localToolSet) nativeGrantKey() string {
	n := t.native
	return projectBinding(n.approval, n.caller, t.threadID, t.grants.Revision).Grant
}

func (t *localToolSet) nativeCheckpoint(op companion.LocalToolCheckpoint) map[string]any {
	view := map[string]any{"tool": op.Tool, "state": "grant_changed", "recovered": true}
	if !t.nativeWritable() || op.Grant != t.nativeGrantKey() || !t.native.live() {
		return view
	}
	if _, _, err := t.nativeAccess(context.Background()); err != nil {
		return view
	}
	t.native.used = true
	// Do not replay an earlier success as a new effect or disclose cached
	// file metadata. The actual current receipt is available via status.
	view["state"] = "needs_review"
	view["task_id"] = op.Target
	view["check_with"] = nativeTaskName
	return view
}

func (t *localToolSet) callNativeChange(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if !t.nativeWritable() || t.traceID == "" || name != nativeTaskName && t.projectPaused() {
		return "", errDirectoryDenied
	}
	access, exe, err := t.nativeAccess(ctx)
	if err != nil {
		return "", err
	}
	n := t.native
	req := tooltask.Request{Protocol: tooltask.Protocol, Tool: projecttask.ID, Caller: n.caller}
	switch name {
	case nativeTaskName:
		var status projectTaskCommand
		if tooltask.Decode(raw, &status) != nil || len(status.ID) != 64 {
			return "", tooltask.ErrInvalid
		}
		if _, err = hex.DecodeString(status.ID); err != nil {
			return "", tooltask.ErrInvalid
		}
		if status.Action != "continue_copy" && (status.PageBytes != nil || status.PageEntries != nil) {
			return "", tooltask.ErrInvalid
		}
		if status.Action == "" {
			status.Action = "status"
		}
		switch status.Action {
		case "status":
		case "continue_copy", "abort_copy", "probe_copy":
			if !t.canControlProject() || t.inspectOnly || t.projectPaused() {
				return "", errDirectoryDenied
			}
		case "cancel", "recover":
			if !t.canControlProject() || (t.inspectOnly || t.projectPaused()) && status.Action == "recover" {
				return "", errDirectoryDenied
			}
		default:
			return "", tooltask.ErrInvalid
		}
		if !t.trackProjectTask(ctx, status.ID) {
			if status.Action != "status" {
				return "", errDirectoryDenied
			}
			return localProcessJSON(map[string]any{"protocol": tooltask.Protocol, "tool": projecttask.ID, "caller": n.caller, "task_id": status.ID, "state": "rejected", "error_code": "access_denied"})
		}
		if status.Action == "continue_copy" || status.Action == "abort_copy" || status.Action == "probe_copy" {
			priorReq := req
			priorReq.Action, priorReq.TaskID = "status", status.ID
			prior, e := access.ChangeTask(ctx, priorReq, n.approval.Targets[n.caller], strings.ToLower(n.approval.Build.Binary))
			if e != nil || prior.TaskID != status.ID || prior.Caller != n.caller || prior.Tool != projecttask.ID || !permitsProjectChange(n.approval.Writes[n.caller], prior.Operation, prior.Effective) {
				return "", errDirectoryDenied
			}
			params, e := projecttask.CopyStep(prior, status.Action, status.PageBytes, status.PageEntries)
			if e != nil {
				return "", e
			}
			req.Action, req.Operation, req.Parameters, req.Resources = "submit", "server_copy", params, []string{"projects"}
			break
		}
		req.Action, req.TaskID = status.Action, status.ID
		if req.Action == "recover" && (n.approval.Build.CanRestore || n.approval.Build.CanRun) {
			// A recovery may consume the backup of an interrupted restore.
			probe := req
			probe.Action = "status"
			prior, e := access.ChangeTask(ctx, probe, n.approval.Targets[n.caller], strings.ToLower(n.approval.Build.Binary))
			if e != nil || prior.State == "rejected" || prior.Operation == projecttask.ProcessRun || !permitsProjectChange(n.approval.Writes[n.caller], prior.Operation, prior.Effective) || prior.Operation == "server_restore" && !t.trackRestore(ctx, prior.Effective) {
				return "", errDirectoryDenied
			}
		}
		return t.projectReceipt(ctx, access, exe, req)
	case nativeRunName:
		if !t.nativeRunAllowed() || !t.processAvailable(ctx) {
			return "", errDirectoryDenied
		}
		req.Action, req.Operation, req.Parameters, req.Resources = "submit", projecttask.ProcessRun, raw, []string{"projects"}
	case nativeChangeName:
		var args struct {
			Operation  string          `json:"operation"`
			Parameters json.RawMessage `json:"parameters"`
		}
		if t.inspectOnly || tooltask.Decode(raw, &args) != nil || args.Operation == projecttask.ProcessRun || !permitsProjectChange(n.approval.Writes[n.caller], args.Operation, args.Parameters) {
			return "", errDirectoryDenied
		}
		req.Action, req.Operation, req.Parameters, req.Resources = "submit", args.Operation, args.Parameters, []string{"projects"}
	default:
		return "", tooltask.ErrInvalid
	}
	key, probe, err := projecttask.FileChangeKey(req)
	if err != nil {
		return "", err
	}
	if req.Operation == "server_restore" && !t.trackRestore(ctx, req.Parameters) {
		return "", errDirectoryDenied
	}
	if probe {
		req.TaskID = localCheckpointKey("project-probe", t.nativeGrantKey(), t.traceID, key, rand.Text())
		return t.projectReceipt(ctx, access, exe, req)
	}
	grant, err := t.fileGrant(ctx)
	if err != nil {
		return "", err
	}
	binding := projectBinding(n.approval, n.caller, t.threadID, t.grants.Revision)
	if t.store == nil || t.store.BindLocalProject(ctx, binding) != nil {
		return "", errDirectoryDenied
	}
	op := companion.LocalToolCheckpoint{Key: localCheckpointKey(nativeChangeName, key), Grant: binding.Grant, Tool: nativeChangeName}
	req.TaskID = localCheckpointKey(op.Grant, t.traceID, op.Key)
	op.Target = req.TaskID
	return t.dispatchCheckpointed(ctx, op, grant, func() (string, string, error) {
		reply, err := t.projectReceipt(ctx, access, exe, req)
		return reply, req.TaskID, err
	})
}

func (t *localToolSet) projectReceipt(ctx context.Context, access projecttask.Access, exe string, req tooltask.Request) (string, error) {
	data, err := t.invokeProject(ctx, access, exe, req)
	if err != nil {
		return "", err
	}
	var child tooltask.Receipt
	if tooltask.Decode(data, &child) != nil {
		return "", tooltask.ErrChanged
	}
	n := t.native
	verified, err := access.VerifyChange(ctx, req, n.approval.Targets[n.caller], strings.ToLower(n.approval.Build.Binary), child)
	if err != nil || (verified.Operation != "" && !permitsProjectChange(n.approval.Writes[n.caller], verified.Operation, verified.Effective)) {
		return "", tooltask.ErrChanged
	}
	n.used = true
	if err = t.ValidateGenerationSources(ctx); err != nil {
		return "", err
	}
	result, err := json.Marshal(verified)
	return string(result), err
}

// The CLI stages the content first. It may publish only after the live
// foreground host echoes its random challenge. On disconnect the pipe closes.
// Serialize that final decision against owner approval replacement; the child
// also checks the directory registry under lock before publishing.
func (t *localToolSet) guardedProjectOutput(ctx context.Context, cmd *exec.Cmd, req tooltask.Request, payload []byte) ([]byte, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, errDirectoryDenied
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, errDirectoryDenied
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return nil, errors.New("独立项目工具无法启动")
	}
	finished := false
	var unlock func()
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		if unlock != nil {
			unlock()
		}
	}()
	if _, err = in.Write(append(payload, '\n')); err != nil {
		return nil, errDirectoryDenied
	}
	var nonce string
	reader := bufio.NewReader(out)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return nil, errDirectoryDenied
		}
		var challenge projecttask.CommitChallenge
		if tooltask.Decode(line, &challenge) == nil && challenge.TaskID == req.TaskID && challenge.Nonce != "" {
			if challenge.Released {
				if unlock == nil || nonce != challenge.Nonce || !(t.native.approval.Build.CanPurge || req.Operation == projecttask.ProcessRun && t.native.approval.Build.CanRun) {
					return nil, errDirectoryDenied
				}
				unlock()
				unlock = nil
				nonce = ""
				continue
			}
			nonce = challenge.Nonce
			if unlock == nil {
				unlock, err = hostfile.Lock(t.projectTools.approvalPath() + ".lock")
				if err != nil {
					return nil, errDirectoryDenied
				}
			}
			if err = t.ValidateGenerationSources(ctx); err == nil {
				_, _, err = t.nativeAccess(ctx)
			}
			if req.Operation == projecttask.ProcessRun && (!t.nativeRunAllowed() || !t.processAvailable(ctx) || t.projectPaused() || !t.projectTaskVisible(ctx, req.TaskID)) {
				err = errDirectoryDenied
			}
			if err != nil || !t.native.live() || ctx.Err() != nil {
				// An EOF rejects publication. Let the CLI discard its staging
				// file and finish the task ledger before returning.
				_ = in.Close()
				_, _ = io.Copy(io.Discard, reader)
				_ = cmd.Wait()
				finished = true
				return nil, errDirectoryDenied
			}
			if err = json.NewEncoder(in).Encode(challenge); err != nil {
				return nil, errDirectoryDenied
			}
			continue
		}
		_ = in.Close()
		if _, err = reader.ReadByte(); err != io.EOF {
			return nil, tooltask.ErrChanged
		}
		err = cmd.Wait()
		finished = true
		if err != nil {
			return nil, errors.New("独立项目工具未正常返回")
		}
		return line, nil
	}
}
