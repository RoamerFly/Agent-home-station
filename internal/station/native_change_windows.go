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
	return n != nil && n.approval.Build.CanWrite && len(n.approval.Writes[n.caller]) > 0
}

func (t *localToolSet) nativeChangeTools() []mcptools.Tool {
	if !t.nativeWritable() {
		return nil
	}
	actions := []string{"status"}
	description := "按 task_id 查询当前入口和批准版本下的原写入任务。默认 status 只返回历史回执，当前文件请另行读取。"
	if t.canControlProject() {
		actions = append(actions, "cancel")
		description += " cancel 请求取消在途任务，须继续查询直至确认，已完成的操作不会撤回。"
		if !t.inspectOnly {
			actions = append(actions, "recover")
			description += " 仅在原工具进程已退出且状态仍不明时，用 recover 核对最终改名。可能恢复原件或确认成品。无法核实时保留现场，禁止重复提交。"
		}
	}
	enum, _ := json.Marshal(actions)
	tools := []mcptools.Tool{mcptools.NewTool(nativeTaskName, description, `{"type":"object","additionalProperties":false,"required":["task_id"],"properties":{"task_id":{"type":"string"},"action":{"type":"string","enum":`+string(enum)+`}}}`)}
	if t.inspectOnly {
		return tools
	}
	ops, _ := json.Marshal(t.native.approval.Writes[t.native.caller])
	return append(tools, mcptools.NewTool(nativeChangeName,
		"独立项目开发工具，路径相对当前入口的 projects。仅限 operation 枚举中的操作。server_mkdir 建目录，parents 可建父目录。server_write 仅新建。server_edit 必须提供原文件完整 expected_sha256，可按字节指定 offset 和 length 替换，默认替换到末尾。文件内容 content 可用 utf8 或 base64。多次写入时 upload 描述替换内容的总字节和完整摘要，每次沿用同一 id，按回执的偏移和前缀摘要续写。probe 查询或 abort 放弃时 content 传空串。重复请求按任务号去重，未确认结果请先查询。",
		`{"type":"object","additionalProperties":false,"required":["operation","parameters"],"properties":{"operation":{"type":"string","enum":`+string(ops)+`},"parameters":{"type":"object","additionalProperties":false,"required":["path"],"properties":{"path":{"type":"string"},"parents":{"type":"boolean"},"content":{"type":"string"},"encoding":{"type":"string","enum":["utf8","base64"]},"expected_sha256":{"type":"string"},"offset":{"type":"integer","minimum":0},"length":{"type":"integer","minimum":0},"upload":{"type":"object","additionalProperties":false,"required":["id","total_bytes","sha256","offset"],"properties":{"id":{"type":"string"},"total_bytes":{"type":"integer","minimum":1},"sha256":{"type":"string"},"offset":{"type":"integer","minimum":0},"prefix_sha256":{"type":"string"},"probe":{"type":"boolean"},"abort":{"type":"boolean"}}}}}}}`))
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
	if !t.nativeWritable() || t.traceID == "" {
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
		if status.Action == "" {
			status.Action = "status"
		}
		switch status.Action {
		case "status":
		case "cancel", "recover":
			if !t.canControlProject() || t.inspectOnly && status.Action == "recover" {
				return "", errDirectoryDenied
			}
		default:
			return "", tooltask.ErrInvalid
		}
		if !t.projectTaskVisible(ctx, status.ID) {
			if status.Action != "status" {
				return "", errDirectoryDenied
			}
			return localProcessJSON(map[string]any{"protocol": tooltask.Protocol, "tool": projecttask.ID, "caller": n.caller, "task_id": status.ID, "state": "rejected", "error_code": "access_denied"})
		}
		if n.taskIDs == nil {
			n.taskIDs = map[string]bool{}
		}
		n.taskIDs[status.ID] = true
		n.used = true
		req.Action, req.TaskID = status.Action, status.ID
		return t.projectReceipt(ctx, access, exe, req)
	case nativeChangeName:
		var args struct {
			Operation  string          `json:"operation"`
			Parameters json.RawMessage `json:"parameters"`
		}
		if t.inspectOnly || tooltask.Decode(raw, &args) != nil || !slices.Contains(n.approval.Writes[n.caller], args.Operation) {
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
	if err != nil || (verified.Operation != "" && !slices.Contains(n.approval.Writes[n.caller], verified.Operation)) {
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
	reader := bufio.NewReader(out)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return nil, errDirectoryDenied
		}
		var challenge projecttask.CommitChallenge
		if tooltask.Decode(line, &challenge) == nil && challenge.TaskID == req.TaskID && challenge.Nonce != "" {
			if unlock == nil {
				unlock, err = hostfile.Lock(t.projectTools.approvalPath() + ".lock")
				if err != nil {
					return nil, errDirectoryDenied
				}
			}
			if err = t.ValidateGenerationSources(ctx); err == nil {
				_, _, err = t.nativeAccess(ctx)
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
