package assistant

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbench/projectbridge"
)

const projectRecord = "chat-project.bin"

var errProjectChanged = errors.New("项目授权已变化，请退出项目会话后重新核对")
var errProjectTool = errors.New("请把独立项目开发工具安装在 publictools，确认已启用且只有一个兼容版本")

type projectProgram struct {
	Path       string `json:"program"`
	Version    string `json:"version"`
	Descriptor string `json:"descriptor"`
	SHA256     string `json:"sha256"`
}
type projectGrant struct {
	Program                 projectProgram
	Directory               string
	History                 string
	ID, Base, Authorization string
	Pin                     chatPin
	Revision                string
	Ops                     []string
}
type projectRequest struct {
	Action    string         `json:"action"`
	Account   string         `json:"account"`
	Login     string         `json:"login"`
	Revision  string         `json:"revision"`
	ReadCache bool           `json:"read_cache"`
	Scope     string         `json:"scope"`
	Project   string         `json:"project"`
	Directory string         `json:"directory"`
	Ops       []string       `json:"operations"`
	Program   projectProgram `json:"approval"`
	Before    string         `json:"before"`
}

func (s *Store) projectProgram() (projectProgram, pluginhost.ToolCatalog, error) {
	var p projectProgram
	if s.ProjectTools == "" {
		return p, pluginhost.ToolCatalog{}, errProjectTool
	}
	catalog, err := pluginhost.DiscoverTools(s.ProjectTools)
	tool, paused := catalog.ProjectForTask()
	if err != nil || paused || tool.ID != projecttask.ID || tool.Status != "ready" || tool.Standalone == nil ||
		tool.Standalone.Protocol != tooltask.Protocol || tool.Standalone.Mode != "cli" || !pluginhost.DependencyCompatible("^0.1.0", tool.Version) ||
		!strings.EqualFold(tool.Standalone.Entrypoint, "Tool.exe") || !slices.Contains(tool.Permissions, "workspace.read") {
		return p, catalog, errProjectTool
	}
	path := filepath.Join(tool.ProgramDirectory(s.ProjectTools), tool.Standalone.Entrypoint)
	f, err := localinput.Open(path)
	if err != nil {
		return p, catalog, errProjectTool
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return p, catalog, errProjectTool
	}
	return projectProgram{Path: path, Version: tool.Version, Descriptor: tool.DescriptorSHA256, SHA256: fmt.Sprintf("%x", h.Sum(nil))}, catalog, nil
}

func (s *Store) projectAccess(g projectGrant) projecttask.Access {
	return projecttask.Access{State: filepath.Join(s.dir, "Projects", g.ID), Caller: s.app, Session: g.ID}
}

func (s *Store) projectVersion(ctx context.Context, g projectGrant) (string, error) {
	r := s.projectAccess(g).Query(ctx, tooltask.Request{Protocol: tooltask.Protocol, Caller: s.app, Tool: projecttask.ID, TaskID: "check", Action: "query", Operation: "server_status", Parameters: json.RawMessage("{}")})
	page, ok := r.Result.(agenthost.DirectoryPage)
	if !ok || r.State != "completed" || len(page.Directories) != 1 || page.Directories[0].ID != "work" || r.Authorization == "" {
		return "", errProjectChanged
	}
	return r.Authorization, nil
}

func (s *Store) projectCurrent(ctx context.Context, g projectGrant) error {
	var live projectGrant
	if ctx.Err() != nil || s.record(projectRecord, &live, nil) != nil || live.ID != g.ID || live.Base != g.Base || live.Program != g.Program || live.Authorization != g.Authorization || !slices.Equal(live.Ops, g.Ops) {
		return errProjectChanged
	}
	v, e := s.projectVersion(ctx, g)
	if e != nil || v != g.Authorization {
		return errProjectChanged
	}
	return nil
}

func (s *Store) projectSession(ctx context.Context, base, token string) (projectGrant, string, error) {
	var g projectGrant
	if token == "" {
		return g, base, nil
	}
	if !sessionDigest.MatchString(token) || s.record(projectRecord, &g, nil) != nil || g.ID != token || g.Base != base || s.projectCurrent(ctx, g) != nil {
		return projectGrant{}, "", errProjectChanged
	}
	p, _, e := s.projectProgram()
	if e != nil || p != g.Program {
		return projectGrant{}, "", errProjectTool
	}
	return g, fmt.Sprintf("%x", sha256.Sum256([]byte(base+":"+g.ID))), nil
}

func (s *Store) registerProjects(mux *http.ServeMux, lib chatLibrary) {
	mux.HandleFunc("POST /api/chat/project", func(w http.ResponseWriter, r *http.Request) {
		var q projectRequest
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		if !readRequest(r, &q) {
			http.Error(w, "授权参数无效", 400)
			return
		}
		data, err := s.projectAction(r.Context(), lib, q)
		respond(w, data, err)
	})
}

func overlapsProject(a, b string) bool {
	inside := func(root, path string) bool {
		rel, e := filepath.Rel(root, path)
		return e == nil && filepath.IsLocal(rel)
	}
	return inside(a, b) || inside(b, a)
}

// This endpoint is an explicit local owner action. Neither paths nor caller,
// session, capability approvals or program selection come from the model.
func (s *Store) projectAction(ctx context.Context, lib chatLibrary, q projectRequest) (any, error) {
	var live projectGrant
	if q.Action == "revoke" {
		// Revocation must work even after the station disconnects or the tool is removed.
		if !sessionDigest.MatchString(q.Project) {
			return nil, errProjectChanged
		}
		err := s.record(projectRecord, &live, func() error {
			if q.Project != live.ID {
				return errProjectChanged
			}
			if s.projectAccess(live).Change("work", "", nil, true) != nil {
				return errProjectChanged
			}
			live = projectGrant{}
			return nil
		})
		return map[string]bool{"revoked": err == nil}, err
	}
	owner, e := resolveChatOwner(lib, q.Account, q.Login)
	if e != nil || owner == "" || q.Login == "" || !lib.ChatAccount(owner, q.Login) {
		return nil, errChatChanged
	}
	history := fmt.Sprintf("project-log-%x.bin", sha256.Sum256([]byte(s.app+"\x00"+owner+"\x00"+q.Login)))
	if q.Action == "records" {
		return s.projectRecords(history, q.Before)
	}
	cfg, e := s.read()
	if e != nil || cfg.Revision == "" || cfg.Revision != q.Revision {
		return nil, errChatChanged
	}
	pin, e := s.chatIdentity(ctx, cfg)
	if e != nil {
		return nil, e
	}
	base := chatScope(s.app, owner, q.Login, cfg.Source, cfg.Revision, pin, q.ReadCache)
	if base != q.Scope {
		return nil, errChatChanged
	}
	p, catalog, e := s.projectProgram()
	if e != nil {
		return nil, e
	}
	if q.Action == "inspect" {
		out := map[string]any{"approval": p}
		if e = s.record(projectRecord, &live, nil); e != nil {
			return nil, e
		}
		if live.ID != "" && live.Base == base && live.Program == p && s.projectCurrent(ctx, live) == nil {
			out["previous"] = live.ID
			out["directory"] = live.Directory
			out["operations"] = live.Ops
		}
		return out, nil
	}
	if q.Action != "grant" || q.Program != p || !filepath.IsAbs(q.Directory) || len(q.Ops) == 0 {
		return nil, errProjectChanged
	}
	dir := filepath.Clean(q.Directory)
	if overlapsProject(dir, filepath.Join(s.base, "AgentHome")) || overlapsProject(dir, s.ProjectTools) ||
		overlapsProject(dir, filepath.Dir(p.Path)) || overlapsProject(dir, filepath.Join(filepath.Dir(s.ProjectTools), "applications")) ||
		overlapsProject(dir, filepath.Join(filepath.Dir(s.ProjectTools), "data")) {
		return nil, errors.New("请选择独立的项目目录，避开程序、账号和配置目录")
	}
	tool, _ := catalog.ProjectForTask()
	for _, right := range q.Ops {
		op := projectOperation(right)
		if op == "" || !slices.ContainsFunc(tool.Capabilities, func(c pluginhost.CatalogCapability) bool {
			return c.ID == op && c.Discoverable && c.Implementation == "ready"
		}) ||
			projectWrite(op) && !slices.Contains(tool.Permissions, "workspace.write") {
			return nil, errors.New("当前工具不支持所选权限，请核对版本")
		}
		if slices.Contains([]string{"edit", "delete_file", "restore_file", "copy_file", "move_file", "rename_file"}, right) && !slices.Contains(q.Ops, "read") {
			return nil, errors.New("编辑、整理、回收与恢复还需允许读取")
		}
	}
	if !lib.ChatAccount(owner, q.Login) {
		return nil, errChatChanged
	}
	g := projectGrant{Program: p, Directory: dir, History: history, Base: base, Pin: pin, Revision: cfg.Revision, ID: fmt.Sprintf("%x", sha256.Sum256([]byte(rand.Text()))), Ops: q.Ops}
	access := s.projectAccess(g)
	local := projecttask.Access{Caller: "local-owner", State: access.State}
	if local.Change("work", dir, slices.Clone(q.Ops), false) != nil || access.Change("work", "", slices.Clone(q.Ops), false) != nil {
		return nil, errors.New("无法授权，请检查目录、链接和权限选择")
	}
	g.Authorization, e = s.projectVersion(ctx, g)
	if e == nil {
		e = s.record(projectRecord, &live, func() error {
			if live.ID != "" && s.projectAccess(live).Change("work", "", nil, true) != nil {
				return errProjectChanged
			}
			live = g
			return nil
		})
	}
	if e != nil {
		_ = access.Change("work", "", nil, true)
		return nil, e
	}
	return map[string]string{"project": g.ID}, nil
}

func (s *Store) projectCall(ctx context.Context, g projectGrant, turn string, ordinal int, op string, params json.RawMessage, check func(context.Context) error) (string, error) {
	if g.ID == "" || !g.allows(op) || check(ctx) != nil {
		return "", errProjectChanged
	}
	p, catalog, err := s.projectProgram()
	if err != nil || p != g.Program {
		return "", errProjectTool
	}
	task := fmt.Sprintf("chat-%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", g.ID, turn, ordinal))))
	req := tooltask.Request{Protocol: tooltask.Protocol, TaskID: task, Caller: s.app, Tool: projecttask.ID, Action: "query", Operation: op, Parameters: params}
	if op != "server_status" {
		req.Resources = []string{"work"}
	}
	if projectWrite(op) {
		req.Action = "submit"
		var body map[string]json.RawMessage
		if json.Unmarshal(params, &body) != nil || body["permanent"] != nil || body["directory"] != nil || body["confirmation"] != nil || body["upload"] != nil || body["transfer"] != nil || body["resume_from"] != nil {
			return "", errors.New("只允许已授权的普通文件操作")
		}
	}
	access := s.projectAccess(g)
	opts := projectbridge.Options{State: access.State, Session: g.ID, Approved: p.SHA256, Authorization: g.Authorization,
		BeforeCommit: func(ctx context.Context) error {
			if e := check(ctx); e != nil {
				return e
			}
			now, _, e := s.projectProgram()
			if e != nil || now != g.Program {
				return errProjectTool
			}
			cfg, e := s.read()
			if e != nil {
				return errChatChanged
			}
			pin, e := s.chatIdentity(ctx, cfg)
			if e != nil {
				return errChatChanged
			}
			if cfg.Revision != g.Revision || pin != g.Pin {
				return errChatChanged
			}
			return check(ctx)
		}}
	var reply bytes.Buffer
	raw, e := json.Marshal(req)
	if e != nil {
		return "", errChatModel
	}
	if projectWrite(op) {
		if e = s.logProjectChange(g, req, nil); e != nil {
			return "", e
		}
	}
	if e = opts.Invoke(ctx, s.app, s.ProjectTools, catalog, bytes.NewReader(raw), &reply); e != nil {
		return "", errors.New("项目任务未能核实，请在项目文件的操作记录中核对，不要重复提交")
	}
	if projectWrite(op) {
		var receipt tooltask.Receipt
		if tooltask.Decode(reply.Bytes(), &receipt) != nil || s.logProjectChange(g, req, &receipt) != nil {
			return "", errors.New("无法保存已核对的任务结果，请先检查项目文件再决定是否重试")
		}
	}
	if e = check(ctx); e != nil {
		return "", e
	}
	return reply.String(), nil
}
