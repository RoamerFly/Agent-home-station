package station

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/tooltask"
)

// Never delegate an entire installed directory to the ordinary workspace
// reader. Only the manifest and its indexed members are visible here.
func (g *wechatFiles) sourceTools() []mcptools.Tool {
	if len(g.evidence.sources) == 0 {
		return nil
	}
	var rows []mcptools.Tool
	for _, spec := range localWorkspaceFileSpecs() {
		if spec.Name == "server_status" {
			spec.Name = wechatFilePrefix + "sources"
			spec.Description = "分页列出本会话获准查读的工具源码、plugin_id、package_digest 与可否创建开发副本。"
			rows = append(rows, spec)
			continue
		}
		if wechatProjectPermission(spec.Name) != "workspace.read" {
			continue
		}
		var schema struct {
			Type       string         `json:"type"`
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
			Extra      bool           `json:"additionalProperties"`
		}
		if json.Unmarshal(spec.InputSchema, &schema) != nil || schema.Properties == nil {
			continue
		}
		schema.Properties["plugin_id"] = map[string]string{"type": "string"}
		schema.Properties["package_digest"] = map[string]string{"type": "string"}
		schema.Properties["path"] = map[string]string{"type": "string", "description": "工具包内相对路径。根目录填 ."}
		schema.Required = append(schema.Required, "plugin_id", "package_digest")
		spec.InputSchema, _ = json.Marshal(schema)
		op := strings.TrimPrefix(spec.Name, "server_")
		spec.Name = wechatFilePrefix + "source_" + op
		spec.Description = "按 wechat_project_sources 返回的 ID 和摘要，只读已登记工具清单内的源码。" + map[string]string{"list": "列出目录。", "read": "按偏移读取文本。", "search": "搜索文本，可用 cursor 继续。"}[op]
		rows = append(rows, spec)
	}
	for _, s := range g.evidence.sources {
		if s.grant.Checkout {
			spec := localCheckoutTool()
			spec.Name = wechatFilePrefix + "checkout"
			spec.Description = "按 wechat_project_sources 中允许 checkout 的 ID 和摘要复制到本会话项目目录，已有副本保留修改。按返回的相对路径用 wechat_project_read 查读，另获编辑权后可用 wechat_project_edit 修改。"
			rows = append(rows, spec)
			break
		}
	}
	return rows
}

func (t *stationAttachmentTools) callGrantedSource(ctx context.Context, g *wechatFiles, action string, raw json.RawMessage) (string, error) {
	grant := g.evidence
	if len(grant.sources) == 0 {
		return "", errWechatProject
	}
	// Use the same permission stamp as the conversation and account readers.
	t.fileTurn.used = g.pin
	var value any
	if action == "sources" {
		var q agenthost.DirectoryQuery
		if strictjson.DecodeKnownFields(raw, &q) != nil {
			return "", errWechatProject
		}
		var dirs []agenthost.Directory
		for _, src := range grant.sources {
			d := agenthost.Directory{Source: "installed_tool", ID: "installed." + src.grant.PluginID, Path: ".", PluginID: src.grant.PluginID, Version: src.pkg.Version, Digest: src.grant.Digest, Operations: []string{"list", "read", "search"}}
			if src.grant.Checkout {
				d.Operations = append(d.Operations, "checkout")
			}
			dirs = append(dirs, d)
		}
		page, e := agenthost.PageDirectories(g.ID, dirs, q)
		if e != nil {
			return "", errWechatProject
		}
		value = page
	} else {
		var in struct {
			ID     string `json:"plugin_id"`
			Digest string `json:"package_digest"`
			localWorkspaceFileInput
		}
		if strictjson.DecodeKnownFields(raw, &in) != nil {
			return "", errWechatProject
		}
		for _, s := range grant.sources {
			if s.grant.PluginID != in.ID || s.grant.Digest != in.Digest {
				continue
			}
			release := t.projects.markActive(in.ID)
			defer release()
			if action == "checkout" {
				if !s.grant.Checkout || !g.Allows("server_write") {
					return "", errWechatProject
				}
				var selector struct {
					ID     string `json:"plugin_id"`
					Digest string `json:"package_digest"`
				}
				if strictjson.DecodeKnownFields(raw, &selector) != nil {
					return "", errWechatProject
				}
				result, e := t.publishWechatSource(ctx, g, s)
				if e != nil {
					return "", errWechatProject
				}
				value = result
			} else {
				op := "server_" + strings.TrimPrefix(action, "source_")
				if op == "server_status" || wechatProjectPermission(op) != "workspace.read" || !filepath.IsLocal(in.Path) {
					return "", errWechatProject
				}
				path, e := localWorkspacePath(localWorkspaceGrant{Directory: s.dir}, in.Path)
				if e != nil {
					return "", errWechatProject
				}
				in.Path = path
				result, e := grant.readSource(ctx, op, in.localWorkspaceFileInput)
				if e != nil {
					return "", errWechatProject
				}
				value = result
			}
			break
		}
	}
	if value == nil || t.wechatFileStamp(ctx) != g.pin {
		return "", errWechatProject
	}
	return localProcessJSON(value)
}

func (t *stationAttachmentTools) publishWechatSource(ctx context.Context, g *wechatFiles, s localToolSource) (map[string]any, error) {
	check := func(c context.Context) error {
		if t.wechatFileStamp(c) != g.pin {
			return errWechatProject
		}
		return nil
	}
	if g.bind(ctx, t.projects, check) != nil {
		return nil, errWechatProject
	}
	rel, e := filepath.Rel(g.dir, s.checkoutPath(g.evidence.home))
	if e != nil || !filepath.IsLocal(rel) {
		return nil, errWechatProject
	}
	params, _ := json.Marshal(map[string]string{"path": filepath.ToSlash(rel)})
	record := tooltask.Request{TaskID: localCheckpointKey("wechat-source-checkout-v1", g.pin, s.grant.PluginID, s.grant.Digest), Operation: wechatFilePrefix + "checkout", Parameters: params}
	started := false
	body, e := s.publish(ctx, g.evidence.home, func(publish func() error) error {
		t.projects.update.Lock()
		defer t.projects.update.Unlock()
		unlock, e := hostfile.Lock(t.projects.approvalPath() + ".lock")
		if e != nil {
			return errWechatProject
		}
		defer unlock()
		if check(ctx) != nil {
			return errWechatProject
		}
		// Existing copies take the no-write path and retain their edits.
		if _, err := t.projects.wechatProjectHistory(g.owner, g.dir, &record, nil); err != nil {
			return errWechatProject
		}
		started = true
		return g.evidence.withWrite(ctx, t, publish)
	})
	var out map[string]any
	if e != nil || json.Unmarshal([]byte(body), &out) != nil {
		return nil, errWechatProject
	}
	out["path"] = filepath.ToSlash(rel)
	if started {
		if _, err := t.projects.wechatProjectHistory(g.owner, g.dir, &record, &tooltask.Receipt{State: "completed"}); err != nil {
			return nil, errWechatProject
		}
		out["task_id"] = record.TaskID
	}
	return out, nil
}
