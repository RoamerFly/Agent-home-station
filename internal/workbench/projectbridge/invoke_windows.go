package projectbridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

// DirectoryRecord keeps only the reviewed item count and scope, not names
// or contents from a preview.
type DirectoryRecord struct {
	Recursive bool `json:"recursive"`
	Entries   int  `json:"entries"`
}

// ProgressProbe distinguishes a progress check from an actual write.
func ProgressProbe(req tooltask.Request) bool {
	type mode struct{ Probe bool }
	var p struct{ Transfer, Batch, Upload mode }
	return json.Unmarshal(req.Parameters, &p) == nil && (p.Transfer.Probe || p.Batch.Probe || p.Upload.Probe)
}

type Chat struct {
	Rights
	State, Authorization string
	Program              Program
}

func (g Chat) Access(caller string) projecttask.Access {
	return projecttask.Access{State: g.State, Caller: caller, Session: g.ID}
}
func (g Chat) Invoke(ctx context.Context, caller, tools string, catalog pluginhost.ToolCatalog, turn string, ordinal int, op string, params json.RawMessage, check func(context.Context) error, log func(tooltask.Request, *tooltask.Receipt) error) (string, error) {
	return g.invoke(ctx, caller, tools, catalog, turn, ordinal, op, params, check, log, false)
}

func (g Chat) invoke(ctx context.Context, caller, tools string, catalog pluginhost.ToolCatalog, turn string, ordinal int, op string, params json.RawMessage, check func(context.Context) error, log func(tooltask.Request, *tooltask.Receipt) error, generated bool) (string, error) {
	if !g.Allows(op) || check(ctx) != nil || IsWrite(op) && log == nil {
		return "", errors.New("请重新核对项目授权")
	}
	task := fmt.Sprintf("chat-%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", g.ID, turn, ordinal))))
	if !generated && (op == "server_write" || op == "server_edit" || op == "server_upload_step") {
		var err error
		op, params, err = g.uploadParams(ctx, caller, task, op, params)
		if err != nil {
			return "", err
		}
		if !g.Allows(op) {
			return "", tooltask.ErrDenied
		}
		generated = true
	}
	if op == "server_copy" || op == "server_copy_step" {
		var err error
		params, err = g.copyParams(ctx, caller, task, op, params)
		if err != nil {
			return "", err
		}
		op = "server_copy"
	}
	req := tooltask.Request{Protocol: tooltask.Protocol, TaskID: task, Caller: caller, Tool: projecttask.ID, Action: "query", Operation: op, Parameters: params}
	if op != "server_status" {
		req.Resources = []string{"work"}
	}
	if IsWrite(op) {
		req.Action = "submit"
		var body map[string]json.RawMessage
		if json.Unmarshal(params, &body) != nil || body["permanent"] != nil || body["confirmation"] != nil || (!generated && body["upload"] != nil) || body["resume_from"] != nil || op != "server_copy" && (body["transfer"] != nil || body["batch"] != nil) {
			return "", errors.New("只允许已授权的项目文件或目录操作")
		}
		if raw := body["directory"]; raw != nil {
			var tree struct {
				Recursive *bool `json:"recursive"`
				Entries   int   `json:"entries"`
			}
			if !g.directory(op) || tooltask.Decode(raw, &tree) != nil || tree.Recursive == nil || tree.Entries < 1 || *tree.Recursive && !slices.Contains(g.Ops, "recursive") {
				return "", errors.New("请核对目录预览及非空目录授权")
			}
		} else if g.directory(op) && !slices.Contains(g.Ops, strings.TrimPrefix(op, "server_")+"_file") {
			return "", errors.New("本操作只允许目录，请提供目录预览结果")
		}
	}
	access := g.Access(caller)
	opts := Options{State: access.State, Session: g.ID, Approved: g.Program.SHA256, Authorization: g.Authorization,
		BeforeCommit: check}
	var reply bytes.Buffer
	raw, e := json.Marshal(req)
	if e != nil {
		return "", errors.New("项目请求无效")
	}
	if IsWrite(op) {
		if e = log(req, nil); e != nil {
			return "", e
		}
	}
	if e = opts.Invoke(ctx, caller, tools, catalog, bytes.NewReader(raw), &reply); e != nil {
		return "", errors.New("项目任务未能核实，请在项目文件的操作记录中核对，不要重复提交")
	}
	if IsWrite(op) {
		var receipt tooltask.Receipt
		if tooltask.Decode(reply.Bytes(), &receipt) != nil || log(req, &receipt) != nil {
			return "", errors.New("无法保存已核对的任务结果，请先检查项目文件再决定是否重试")
		}
	}
	if e = check(ctx); e != nil {
		return "", e
	}
	return reply.String(), nil
}

// A chat may choose the page size, never the staging key, offset or prefix.
func (g Chat) copyParams(ctx context.Context, caller, task, op string, raw json.RawMessage) (json.RawMessage, error) {
	if op == "server_copy_step" {
		var step struct {
			ID      string `json:"task_id"`
			Action  string `json:"action"`
			Bytes   *int64 `json:"page_bytes"`
			Entries *int   `json:"page_entries"`
		}
		if tooltask.Decode(raw, &step) != nil || !strings.HasPrefix(step.ID, "chat-") {
			return nil, tooltask.ErrInvalid
		}
		probe := tooltask.Request{Protocol: tooltask.Protocol, TaskID: step.ID, Caller: caller, Tool: projecttask.ID, Action: "status"}
		prior, err := g.Access(caller).ChangeTask(ctx, probe, g.Authorization, strings.ToLower(g.Program.SHA256))
		if err != nil || prior.TaskID != step.ID || prior.Caller != caller || prior.Tool != projecttask.ID {
			return nil, tooltask.ErrChanged
		}
		if prior.State != "partial" || prior.Operation != "server_copy" {
			return nil, errors.New("找不到当前授权的可续传复制任务，请先核对项目任务列表和首次复制记录")
		}
		return projecttask.CopyStep(prior, step.Action, step.Bytes, step.Entries)
	}
	var body map[string]json.RawMessage
	if tooltask.Decode(raw, &body) != nil {
		return nil, tooltask.ErrInvalid
	}
	for key := range body {
		switch key {
		case "path", "source", "expected_sha256", "resource_version", "directory", "total_bytes", "page_bytes", "page_entries":
		default:
			return nil, tooltask.ErrInvalid
		}
	}
	if body["page_entries"] != nil {
		var entries int
		if body["directory"] == nil || body["page_bytes"] != nil || body["total_bytes"] != nil || json.Unmarshal(body["page_entries"], &entries) != nil || entries < 1 {
			return nil, tooltask.ErrInvalid
		}
		body["batch"], _ = json.Marshal(map[string]any{"id": task, "page_entries": entries})
		delete(body, "page_entries")
	} else if body["page_bytes"] != nil || body["total_bytes"] != nil {
		var size int64
		var total *int64
		if body["directory"] != nil || json.Unmarshal(body["page_bytes"], &size) != nil || size < 1 || json.Unmarshal(body["total_bytes"], &total) != nil || total == nil || *total < 0 {
			return nil, tooltask.ErrInvalid
		}
		body["transfer"], _ = json.Marshal(map[string]any{"id": task, "page_bytes": size, "total_bytes": *total})
		delete(body, "page_bytes")
		delete(body, "total_bytes")
	}
	return json.Marshal(body)
}
