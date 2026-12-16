package projectbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

// WorkVersion checks the effective root, including its filesystem identity
// and the intersection of the owner's rights and this session's rights.
func WorkVersion(ctx context.Context, access projecttask.Access) (string, error) {
	r := access.Query(ctx, tooltask.Request{Protocol: tooltask.Protocol, Caller: access.Caller, Tool: projecttask.ID, TaskID: "check", Action: "query", Operation: "server_status", Parameters: json.RawMessage("{}")})
	page, ok := r.Result.(agenthost.DirectoryPage)
	if !ok || r.State != "completed" || len(page.Directories) != 1 || page.Directories[0].ID != "work" || r.Authorization == "" {
		return "", errors.New("原项目目录不可用、已被替换或权限已撤销")
	}
	return r.Authorization, nil
}

// Review is diagnostic only. Invocations still check live access and tool
// integrity, including immediately before a write.
func Review(ctx context.Context, access projecttask.Access, version string, previous, current Program, catalog pluginhost.ToolCatalog) string {
	switch {
	case current.Path == "":
		for _, issue := range catalog.Issues {
			if issue.ID == projecttask.ID && !issue.Optional {
				return explainIssue(issue)
			}
		}
		return ErrTool.Error()
	case previous.Version != current.Version:
		return fmt.Sprintf("项目开发工具版本已从 %s 变为 %s", previous.Version, current.Version)
	case previous.Path != current.Path:
		return "项目开发工具的安装位置已变化"
	case previous.SHA256 != current.SHA256:
		return "项目开发工具的程序摘要已变化"
	case previous.Descriptor != current.Descriptor:
		return "项目开发工具的清单已变化"
	}
	actual, err := WorkVersion(ctx, access)
	if err != nil {
		return err.Error()
	}
	if actual != version {
		return "项目目录的授权版本已变化"
	}
	return ""
}
