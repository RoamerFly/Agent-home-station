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
	req := tooltask.Request{Protocol: tooltask.Protocol, TaskID: task, Caller: caller, Tool: projecttask.ID, Action: "query", Operation: op, Parameters: params}
	if op != "server_status" {
		req.Resources = []string{"work"}
	}
	if IsWrite(op) {
		req.Action = "submit"
		var body map[string]json.RawMessage
		if json.Unmarshal(params, &body) != nil || body["permanent"] != nil || body["confirmation"] != nil || (!generated && body["upload"] != nil) || body["transfer"] != nil || body["resume_from"] != nil || body["batch"] != nil {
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
