// Package externalbridge binds explicitly selected text tools to one local
// registration. Only the host opens that file; the model sees selected schemas.
package externalbridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"wechat-bot/internal/localinput"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/plugins"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/strictjson"
)

var ErrAccess = errors.New("登记文件、工具版本或授权已变化，请关闭外部工具后重新核对")
var errConfig = errors.New("请核对本机登记 JSON、服务名称、工具参数和凭据配置")

type Entry struct {
	ID          string          `json:"id"`
	Action      string          `json:"action"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"input_schema"`
	Server      string          `json:"server,omitempty"`
	Cancel      bool            `json:"can_cancel,omitempty"`
}
type Grant struct {
	Program portablebridge.Approval `json:"program"`
	File    string                  `json:"file"`
	Digest  string                  `json:"digest"`
	Entries []Entry                 `json:"entries"`
}
type Server struct {
	Loaded bool   `json:"loaded"`
	ID     string `json:"id"`
	More   bool   `json:"more"`
	cursor string
}
type Review struct {
	Grant
	Servers []Server `json:"servers"`
}
type config struct {
	Connections []plugins.Installed     `json:"connections"`
	Servers     []mcptools.ServerConfig `json:"mcp_servers"`
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func discover(root string) (portablebridge.Approval, portablebridge.Package, error) {
	return discoverFor(root, false)
}
func discoverFor(root string, existing bool) (portablebridge.Approval, portablebridge.Package, error) {
	c, e := pluginhost.DiscoverTools(root)
	if existing {
		c = c.ForExistingJobs("external-tools")
	}
	if e == nil {
		a, p := portablebridge.Discover(root, "external-tools", ">=0.6.4 <0.7.0", c)
		if a.Descriptor != "" && p.Files["runtime/ExternalHost.exe"] != "" && p.Files["runtime/main.py"] != "" && slices.ContainsFunc(c.Tools, func(v pluginhost.CatalogTool) bool {
			return v.ID == "external-tools" && slices.Contains(v.Permissions, "network")
		}) {
			return a, p, nil
		}
	}
	return portablebridge.Approval{}, portablebridge.Package{}, errors.New("请在 publictools 安装并启用一份外部工具连接 external-tools 0.6.4 或兼容版本")
}

// Program returns only the identity of a ready package, never a tool grant.
func Program(root string) portablebridge.Approval { a, _, _ := discover(root); return a }
func open(path string) (*localinput.File, []byte, error) {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".json") {
		return nil, nil, errConfig
	}
	f, e := localinput.Open(path)
	if e != nil {
		return nil, nil, errConfig
	}
	b, e := io.ReadAll(f)
	if e != nil || int64(len(b)) != f.Size {
		f.Close()
		return nil, nil, errConfig
	}
	return f, b, nil
}

// Include literal authentication headers as well as the tool's secret placeholders.
// Do not copy credential values into a grant, a catalog page or a model message.
func (cfg config) safe(raw []byte) bool {
	for _, c := range cfg.Connections {
		if !c.Enabled {
			continue
		}
		for _, t := range c.Manifest.Tools {
			if mcptools.CheckStoredMCPResult(mcptools.ServerConfig{URL: t.URL, Headers: t.Headers}, raw) != nil {
				return false
			}
			if t.Poll != nil && mcptools.CheckStoredMCPResult(mcptools.ServerConfig{URL: t.Poll.URL, Headers: t.Poll.Headers}, raw) != nil {
				return false
			}
			if t.Job != nil && t.Job.Cancel != nil && mcptools.CheckStoredMCPResult(mcptools.ServerConfig{URL: t.Job.Cancel.URL, Headers: t.Job.Cancel.Headers}, raw) != nil {
				return false
			}
		}
		if mcptools.CheckStoredMCPResult(mcptools.ServerConfig{Headers: mapSecrets(c.Secrets)}, raw) != nil {
			return false
		}
	}
	for _, s := range cfg.Servers {
		if s.Enabled && mcptools.CheckStoredMCPResult(s, raw) != nil {
			return false
		}
	}
	return true
}
func mapSecrets(values map[string]string) map[string]string {
	h := map[string]string{}
	for k, v := range values {
		h["secret-"+k] = v
	}
	return h
}
func safeOutput(f *localinput.File, data []byte) bool {
	b, e := io.ReadAll(io.NewSectionReader(f, 0, f.Size))
	var cfg config
	return e == nil && int64(len(b)) == f.Size && json.Unmarshal(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}), &cfg) == nil && cfg.safe(data)
}

func Inspect(root, path string) (Review, error) {
	var r Review
	a, _, e := discover(root)
	if e != nil {
		return r, e
	}
	f, b, e := open(path)
	if e != nil {
		return r, e
	}
	defer f.Close()
	r.Program, r.File, r.Digest = a, filepath.Clean(path), digest(b)
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	var cfg config
	if _, e = strictjson.Decode(b); e != nil || strictjson.DecodeKnownFields(b, &cfg) != nil {
		return Review{}, errConfig
	}
	bridge, e := plugins.NewExternalBridge(cfg.Connections)
	if e != nil {
		return Review{}, errConfig
	}
	for _, tool := range append(bridge.Protocol().Tools, bridge.TaskTools()...) {
		if tool.Poll != nil && tool.Job == nil || tool.MediaKind != "" || tool.MediaURLPath != "" || tool.Poll != nil && tool.Poll.MediaURLPath != "" {
			continue
		}
		v := Entry{Action: "call", Name: tool.Name, Description: tool.Description, Schema: tool.InputSchema}
		if tool.Job != nil {
			task, e := bridge.Task(tool.Name)
			if e != nil {
				return Review{}, errConfig
			}
			v.Action, v.Cancel = "start", task.CanCancel
		}
		v.ID = v.Action + ":" + v.Name
		data, _ := json.Marshal(v)
		if bridge.CheckStoredResponse(v.Name, data, "") != nil {
			return Review{}, errConfig
		}
		r.Entries = append(r.Entries, v)
	}
	ids := map[string]bool{}
	for _, s := range cfg.Servers {
		if !s.Enabled {
			continue
		}
		if ids[s.ID] || s.ID == "" {
			return Review{}, errConfig
		}
		ids[s.ID] = true
		if s.Normalized().Transport == "http" {
			r.Servers = append(r.Servers, Server{ID: s.ID, More: true})
		}
	}
	data, _ := json.Marshal([]any{r.Entries, r.Servers})
	if !cfg.safe(data) {
		return Review{}, errConfig
	}
	if len(r.Entries)+len(r.Servers) == 0 {
		return Review{}, errors.New("登记文件中没有启用的 HTTP 文本工具、Job 或 HTTP MCP 服务")
	}
	return r, nil
}
func (g Grant) pin(root string) (*localinput.File, portablebridge.Package, error) {
	return g.pinFor(root, false)
}
func (g Grant) pinFor(root string, existing bool) (*localinput.File, portablebridge.Package, error) {
	a, p, e := discoverFor(root, existing)
	if e != nil || a != g.Program {
		return nil, p, ErrAccess
	}
	f, b, e := open(g.File)
	if e != nil {
		return nil, p, ErrAccess
	}
	if digest(b) != g.Digest {
		f.Close()
		return nil, p, ErrAccess
	}
	return f, p, nil
}

// CheckSession retains the original file and executable binding for existing
// jobs. Invoke separately requires an enabled package for every new action.
func (g Grant) CheckSession(root string) error {
	f, _, e := g.pinFor(root, true)
	if e == nil {
		f.Close()
	}
	return e
}
func (g Grant) Check(root string) error {
	f, _, e := g.pin(root)
	if e == nil {
		f.Close()
	}
	return e
}
func (r Review) Select(ids []string) (Grant, error) {
	g := r.Grant
	g.Entries = nil
	seen := map[string]bool{}
	for _, id := range ids {
		i := slices.IndexFunc(r.Entries, func(v Entry) bool { return v.ID == id })
		if i < 0 || seen[id] {
			return Grant{}, ErrAccess
		}
		seen[id] = true
		g.Entries = append(g.Entries, r.Entries[i])
	}
	if len(g.Entries) == 0 {
		return Grant{}, ErrAccess
	}
	return g, nil
}

// Loading a page contacts exactly the service selected in the owner dialog.
// The caller retains the cursor and reviewed schemas. No arbitrary server,
// schema or cursor is accepted from a model or from the grant request.
func (r Review) Page(ctx context.Context, root, id string, check func(context.Context) error) (Review, error) {
	idx := slices.IndexFunc(r.Servers, func(v Server) bool { return v.ID == id && v.More })
	if idx < 0 {
		return Review{}, ErrAccess
	}
	f, p, e := r.pin(root)
	if e != nil {
		return Review{}, e
	}
	defer f.Close()
	args := []string{"--config", r.File, "mcp-list", id}
	if cursor := r.Servers[idx].cursor; cursor != "" {
		args = append(args, "--cursor="+cursor)
	}
	data, fail, guard := p.ExecutePublic(ctx, r.Program.Python, args, check, check)
	var page struct {
		OK    bool
		Tools []Entry
		Next  string `json:"next_cursor"`
	}
	if fail != nil || guard != nil || json.Unmarshal(data, &page) != nil || !page.OK || !safeOutput(f, data) {
		return Review{}, errors.New("无法读取该 HTTP MCP 目录，请检查服务和登记权限")
	}
	r.Servers = slices.Clone(r.Servers)
	r.Entries = slices.Clone(r.Entries)
	r.Servers[idx].Loaded = true
	r.Servers[idx].cursor, r.Servers[idx].More = page.Next, page.Next != ""
	for _, t := range page.Tools {
		raw, ok := strings.CutPrefix(t.Name, id+"__")
		if !ok || raw == "" || len(t.Schema) == 0 {
			return Review{}, ErrAccess
		}
		v := Entry{ID: "mcp:" + url.PathEscape(id) + "/" + url.PathEscape(raw), Action: "mcp-call", Server: id, Name: raw, Description: t.Description, Schema: t.Schema}
		if slices.ContainsFunc(r.Entries, func(a Entry) bool { return a.ID == v.ID }) {
			return Review{}, errors.New("MCP 返回重名工具，请刷新并重新核对")
		}
		r.Entries = append(r.Entries, v)
	}
	return r, nil
}
