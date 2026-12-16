package station

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/fishidentity"
	"wechat-bot/internal/identity"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/pluginruntime"
	"wechat-bot/internal/projectplugin"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/workspacefs"
)

const wechatFilePrefix = "wechat_project_"

type wechatFileTurn struct {
	listed, used string
	ordinal      int
}

var errWechatProject = errors.New("微信项目文件授权、消息来源或工具版本无效，请重新核对")

// Policy maps belong to one immutable worker run. Policy changes block the run
// before the replacement becomes active. Owner and local grants are live.
type wechatProjectScope struct {
	worker                      *stationWechatWorker
	reply, read, write, account map[string]time.Time
	grants                      *localToolGrantsStore
}

type wechatProjectGrant struct {
	host                                         *localProjectToolHost
	installed                                    pluginhost.InstalledPackage
	tools                                        []projectplugin.Tool
	sources                                      []localToolSource
	home                                         localWorkspaceGrant
	ownerRevision, configRevision, eventRevision int
	grantsRevision                               uint64
	global                                       bool
	accountRoot, version, event                  string
}

func wechatProjectPermission(name string) string {
	switch name {
	case "server_status", "server_list", "server_read", "server_search":
		return "workspace.read"
	case "server_write", "server_edit":
		return "workspace.write"
	}
	return ""
}

func (t *stationAttachmentTools) wechatProjectGrant(ctx context.Context) (*wechatProjectGrant, error) {
	return t.wechatFileGrant(ctx, false)
}

// Both adapters require the original visible owner message, the current
// conversation policy and a live home grant. Only the legacy one needs Python.
func (t *stationAttachmentTools) wechatFileGrant(ctx context.Context, independent bool) (*wechatProjectGrant, error) {
	s, in := t.projectScope, t.trace
	if s == nil || s.grants == nil || t.native == nil || t.blocked == nil || !t.scopeAllowed(in, s.read) {
		return nil, errWechatProject
	}
	proof, err := t.ownerMessage(ctx)
	if err != nil {
		return nil, err
	}
	grants, err := s.grants.load()
	if err != nil || !grants.Files {
		return nil, errWechatProject
	}
	return t.projectFromOwner(ctx, independent, proof, grants)
}

type ownerMessageProof struct {
	state         stationWechatOwnerState
	stamp         time.Time
	event         string
	revision      uint64
	eventRevision int
}

func (t *stationAttachmentTools) ownerMessage(ctx context.Context) (*ownerMessageProof, error) {
	s, in := t.projectScope, t.trace
	if s == nil || s.worker == nil || t.store == nil || t.native == nil || t.blocked == nil || t.projects == nil ||
		in.Channel != "wechat" || in.Mode != "direct" || !in.Directed || in.HistoricalReview || in.BackgroundResult || in.ConversationDelivery ||
		in.SourceOnlyContext || in.OriginTraceID != "" || in.TaskID != "" || in.PrivateQuote != "" || t.cross != nil || in.TraceID == "" || in.Sender == "" ||
		in.IsGroup != wechatapp.ValidGroup(in.Thread) || (!in.IsGroup && in.Thread != in.Sender) ||
		t.crossConnection != s.worker.connectionID || t.crossConnection != wechatapp.ConnectionID(in.Account) ||
		!t.scopeAllowed(in, s.reply) || ctx.Err() != nil {
		return nil, errWechatProject
	}
	source, ok := t.store.SourceForInput(in)
	if !ok || source.MessageID != in.TraceID || source.Sender != in.Sender || source.Account != in.Account || source.Thread != in.Thread {
		return nil, errWechatProject
	}
	stamp, err := time.Parse(time.RFC3339Nano, source.OccurredAt)
	when, _ := time.Parse(time.RFC3339Nano, in.MessageTime)
	if err != nil || !stamp.Equal(when) {
		return nil, errWechatProject
	}
	event, err := t.store.ReadEvent(ctx, []string{companion.ScopeID(in.Channel, in.Account, in.Thread)}, source.EventID)
	if err != nil || event.Role != "user" || event.Sender != in.Sender || event.Revision < 1 {
		return nil, errWechatProject
	}
	s.worker.ownerMu.Lock()
	state, err := readStationWechatOwner(s.worker, in.Account)
	s.worker.ownerMu.Unlock()
	b := state.Binding
	if err != nil || b == nil || b.Sender != in.Sender || stamp.Before(b.BoundAt) {
		return nil, errWechatProject
	}
	record, err := t.projects.home.identity.Read()
	if err != nil || record.LocalOwner == nil || !record.LocalOwner.HomeAccess || record.LocalOwner.ID != b.Owner || record.FishID != b.Fish {
		return nil, errWechatProject
	}
	return &ownerMessageProof{state: state, stamp: stamp, event: localCheckpointKey(source.EventID, event.Hash), revision: record.LocalOwner.Revision, eventRevision: event.Revision}, nil
}

func (t *stationAttachmentTools) projectFromOwner(ctx context.Context, independent bool, proof *ownerMessageProof, grants localToolGrants) (*wechatProjectGrant, error) {
	s, in := t.projectScope, t.trace
	state, stamp := proof.state, proof.stamp
	b := state.Binding
	account := localCheckpointKey("wechat-project-account", b.Fish, b.Owner, t.crossConnection, in.Account)
	root := filepath.Join(t.projects.home.root, "WeChat Projects", account[:32], "conversations")
	if rel, e := filepath.Rel(root, t.projects.home.dataDir); e == nil && (rel == "." || filepath.IsLocal(rel)) {
		return nil, errWechatProject
	}
	directory := filepath.Join(root, localCheckpointKey(account, in.Thread)[:32])
	g := &wechatProjectGrant{global: !in.IsGroup && t.scopeAllowed(in, s.account), grantsRevision: grants.Revision, ownerRevision: state.Revision, accountRoot: root,
		event: proof.event, eventRevision: proof.eventRevision,
		home: localWorkspaceGrant{FishID: b.Fish, OwnerID: b.Owner, Revision: proof.revision, Directory: directory}}
	if independent {
		g.version = localCheckpointKey("wechat-native-files-v1", directory, state.Revision, b.Sender, proof.revision, grants.Revision, s.reply[in.Thread], s.read[in.Thread], s.write[in.Thread])
		g.loadWechatSources(ctx, t, grants, state, stamp, t.scopeAllowed(in, s.write))
		return g, nil
	}
	if !t.projects.runtimeReady() {
		return nil, errWechatProject
	}
	host, err := t.projects.forFish(b.Fish)
	if err != nil {
		return nil, errWechatProject
	}
	catalog, installed, err := projectplugin.Catalog(ctx, host.store)
	if err != nil || !slices.Contains(installed.Permissions, "workspace.read") {
		return nil, errWechatProject
	}
	cfg, err := host.store.Configuration(ctx, projectplugin.ID)
	if err != nil {
		return nil, errWechatProject
	}
	g.host, g.installed, g.configRevision = host, installed, cfg.Revision
	write := t.scopeAllowed(in, s.write)
	for _, tool := range catalog {
		permission := wechatProjectPermission(tool.Name)
		if permission != "" && permission == tool.Permission && tool.Operation == strings.TrimPrefix(tool.Name, "server_") &&
			slices.Contains(installed.Permissions, permission) && (permission == "workspace.read" || write) {
			g.tools = append(g.tools, tool)
		}
	}
	if !slices.ContainsFunc(g.tools, func(row projectplugin.Tool) bool { return row.Name == "server_status" }) {
		return nil, errWechatProject
	}
	g.version = localCheckpointKey("wechat-files-v1", directory, state.Revision, b.Sender, proof.revision, grants.Revision,
		s.reply[in.Thread], s.read[in.Thread], s.write[in.Thread], s.account[in.Thread], g.global, g.tools, installed.Digest, installed.Revision, cfg.Revision)
	g.loadWechatSources(ctx, t, grants, state, stamp, slices.ContainsFunc(g.tools, func(tool projectplugin.Tool) bool { return tool.Name == "server_write" }))
	return g, nil
}

func (g *wechatProjectGrant) check(ctx context.Context, t *stationAttachmentTools) error {
	current, err := t.wechatProjectGrant(ctx)
	if err != nil || current.host != g.host || current.version != g.version || current.event != g.event || current.eventRevision != g.eventRevision {
		return errWechatProject
	}
	return nil
}

func (t *stationAttachmentTools) ValidateGenerationSources(ctx context.Context) error {
	if err := t.readers.validate(ctx); err != nil {
		return err
	}
	if err := t.checkCrossResults(ctx); err != nil {
		return err
	}
	for _, proof := range t.audioUsed {
		if !proof.current(ctx, t) {
			return errAudioAccess
		}
	}
	if t.fileTurn.used != "" && t.fileTurn.used != t.wechatFileStamp(ctx) {
		return errWechatProject
	}
	if t.projectUsed != nil {
		return t.projectUsed.check(ctx, t)
	}
	return nil
}

func (t *stationAttachmentTools) wechatProjectTools(ctx context.Context) []mcptools.Tool {
	g, err := t.wechatProjectGrant(ctx)
	if err != nil {
		return nil
	}
	// Package descriptions also document admin-only mounts and execution.
	// Use the host descriptions for the six file primitives this adapter offers.
	descriptions := map[string]string{}
	for _, spec := range localWorkspaceFileSpecs() {
		descriptions[spec.Name] = spec.Description
	}
	var tools []mcptools.Tool
	for _, row := range g.tools {
		schema, err := strictjson.Decode(row.Schema)
		obj, ok := schema.(map[string]any)
		if err != nil || !ok {
			continue
		}
		props, ok := obj["properties"].(map[string]any)
		if !ok {
			continue
		}
		delete(props, "fish_home")
		desc := descriptions[row.Name] + " 默认使用本微信会话的项目目录。"
		if len(g.sources) > 0 && row.Permission == "workspace.read" {
			desc += " server_status 列出的 installed_tool 仅限查读，使用其绝对路径且不传 global。tool_checkout 是本会话开发副本。"
		}
		if !g.global || row.Permission == "workspace.write" {
			delete(props, "global")
		} else {
			desc += " 账号范围只读，每次需指定 global=true。"
			props["global"] = map[string]string{"type": "boolean", "description": "仅本人私聊可显式只读本账号所有会话的项目目录。"}
		}
		raw, _ := json.Marshal(obj)
		tools = append(tools, mcptools.Tool{Name: row.Name, Description: desc, InputSchema: raw})
	}
	if slices.ContainsFunc(g.sources, func(s localToolSource) bool { return s.grant.Checkout }) {
		tools = append(tools, localCheckoutTool())
	}
	return tools
}

type wechatProjectPolicy struct {
	t             *stationAttachmentTools
	g             *wechatProjectGrant
	row           projectplugin.Tool
	invocation    pluginhost.Invocation
	args, request json.RawMessage
	global        bool
	mu            sync.Mutex
	served        bool
	observation   *wechatProjectObservation
}

type wechatProjectObservation struct {
	Value json.RawMessage `json:"value,omitempty"`
	Error string          `json:"error,omitempty"`
}

func (p *wechatProjectPolicy) Check(ctx context.Context, j pluginhost.Job, cap pluginhost.Capability) error {
	g := p.g
	if j.Plugin != projectplugin.ID || j.Tool != projectplugin.Capability(p.row.Permission) || cap.Async || cap.ID != "" && cap.ID != j.Tool ||
		j.PackageDigest != g.installed.Digest || j.Version != g.installed.Package.Version || j.ConfigRevision != strconv.Itoa(g.configRevision) ||
		!reflect.DeepEqual(j.Context, p.invocation) || !strictjson.Matches(j.Arguments, p.request) {
		return errWechatProject
	}
	if j.ID != "" {
		current, err := g.host.store.Job(ctx, j.ID)
		if err != nil || current.Revision != j.Revision || current.CancelRequested {
			return errWechatProject
		}
	}
	return g.check(ctx, p.t)
}

func (p *wechatProjectPolicy) Service(ctx context.Context, j pluginhost.Job, cap pluginhost.Capability, method string, raw json.RawMessage) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.served || !projectplugin.AllowsMethod(p.row.Permission, method) || !strictjson.Matches(raw, map[string]any{"tool": p.row.Name, "operation": p.row.Operation, "arguments": p.args}) {
		return nil, errWechatProject
	}
	if err := p.Check(ctx, j, cap); err != nil {
		return nil, err
	}
	p.served = true
	value, err := p.execute(ctx)
	if check := p.Check(ctx, j, cap); check != nil {
		return nil, check
	}
	obs := &wechatProjectObservation{}
	if err != nil {
		obs.Error = err.Error()
	} else if obs.Value, err = json.Marshal(value); err != nil {
		return nil, err
	}
	p.observation = obs
	return json.Marshal(obs)
}

func (p *wechatProjectPolicy) Validate(ctx context.Context, j pluginhost.Job, cap pluginhost.Capability, raw json.RawMessage) (pluginruntime.VerifiedResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	obs := p.observation
	if obs == nil || !strictjson.Matches(raw, map[string]any{"observation": obs, "value": obs.Value, "error": obs.Error}) {
		return pluginruntime.VerifiedResult{}, errWechatProject
	}
	if err := p.Check(ctx, j, cap); err != nil {
		return pluginruntime.VerifiedResult{}, err
	}
	private, _ := json.Marshal(obs)
	public, _ := json.Marshal(map[string]bool{"host_observed": true, "succeeded": obs.Error == ""})
	return pluginruntime.VerifiedResult{Result: public, Private: private}, nil
}

func (p *wechatProjectPolicy) execute(ctx context.Context) (any, error) {
	g := p.g
	grant := g.home
	source, mode := "wechat_conversation", "read"
	if p.global {
		if !g.global || p.row.Permission != "workspace.read" {
			return nil, errWechatProject
		}
		grant.Directory, source = g.accountRoot, "wechat_account"
	}
	var ops []string
	for _, row := range g.tools {
		if row.Operation == "status" {
			continue
		}
		if row.Permission == "workspace.write" {
			if p.global {
				continue
			}
			mode = "files"
		}
		ops = append(ops, row.Operation)
	}
	root, err := workspacefs.EnsurePath(grant.Directory)
	if err != nil {
		return nil, errors.New("微信项目目录不可用")
	}
	defer root.Close()
	if p.row.Name == "server_status" {
		var q agenthost.DirectoryQuery
		if err := json.Unmarshal(p.args, &q); err != nil {
			return nil, errors.New("目录查询参数无效")
		}
		dirs := []agenthost.Directory{{ID: source, Path: grant.Directory, Source: source, Operations: ops}}
		if !p.global {
			projects, err := workspacefs.EnsureDirectory(root, "projects")
			if err != nil {
				return nil, errors.New("微信项目子目录不可用")
			}
			projects.Close()
			dirs = append(dirs, agenthost.Directory{ID: "projects", Parent: source, Path: filepath.Join(grant.Directory, "projects"), Source: "projects", Operations: ops})
		}
		if !p.global {
			dirs = append(dirs, g.sourceDirectories(ops)...)
		}
		page, err := agenthost.PageDirectories(g.version, dirs, q)
		if err != nil {
			return nil, err
		}
		return struct {
			agenthost.DirectoryPage
			Mode  string   `json:"mode"`
			Roots []string `json:"roots"`
		}{page, mode, []string{grant.Directory}}, nil
	}
	var input localWorkspaceFileInput
	if json.Unmarshal(p.args, &input) != nil {
		return nil, errors.New("文件参数无效")
	}
	path, err := localWorkspacePath(grant, input.Path)
	if err != nil {
		if !p.global && p.row.Permission == "workspace.read" && filepath.IsAbs(input.Path) {
			return g.readSource(ctx, p.row.Name, input)
		}
		return nil, agenthost.ErrPathOutsideRoots
	}
	encoded, err := json.Marshal(input.hostInput(path))
	if err != nil {
		return nil, err
	}
	host := localWorkspaceFileHost(grant)
	host.Config.Mode = mode
	if p.row.Permission == "workspace.read" {
		return host.Call(ctx, p.row.Name, encoded)
	}
	var result any
	err = g.withWrite(ctx, p.t, func() error {
		var e error
		result, e = host.Call(ctx, p.row.Name, encoded)
		return e
	})
	return result, err
}

func (g *wechatProjectGrant) withWrite(ctx context.Context, t *stationAttachmentTools, write func() error) error {
	s := t.projectScope
	grant := g.home
	s.worker.ownerMu.Lock()
	defer s.worker.ownerMu.Unlock()
	current, err := readStationWechatOwner(s.worker, t.trace.Account)
	if err != nil || current.Revision != g.ownerRevision || current.Binding == nil || current.Binding.Sender != t.trace.Sender {
		return errWechatProject
	}
	s.grants.mu.Lock()
	defer s.grants.mu.Unlock()
	grants, err := s.grants.readLocked()
	if err != nil || !grants.Files || grants.Revision != g.grantsRevision {
		return errWechatProject
	}
	return t.projects.home.identity.GuardHome(grant.FishID, grant.OwnerID, grant.Revision, func(fishidentity.Record) error {
		if t.blocked() || ctx.Err() != nil {
			return errWechatProject
		}
		return write()
	})
}

func (t *stationAttachmentTools) callWechatProject(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if t.projects == nil || t.projectScope == nil {
		return "", errWechatProject
	}
	release := t.projects.markActive(projectplugin.ID)
	defer release()
	g, err := t.wechatProjectGrant(ctx)
	if err != nil {
		return "", err
	}
	if name == localCheckoutName {
		return t.checkoutWechatSource(ctx, g, raw)
	}
	idx := slices.IndexFunc(g.tools, func(tool projectplugin.Tool) bool { return tool.Name == name })
	if idx < 0 {
		return "", errWechatProject
	}
	row := g.tools[idx]
	value, err := strictjson.Decode(raw)
	args, ok := value.(map[string]any)
	if !ok || err != nil {
		return "", errors.New("项目请求需要有效的 JSON 对象")
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(row.Schema, &schema) != nil {
		return "", errWechatProject
	}
	for key := range args {
		if schema.Properties[key] == nil || key == "fish_home" {
			return "", errWechatProject
		}
	}
	global := false
	if v, has := args["global"]; has {
		global, ok = v.(bool)
		if !ok || global && (!g.global || row.Permission != "workspace.read") {
			return "", errWechatProject
		}
	}
	encoded, _ := json.Marshal(args)
	request, _ := json.Marshal(map[string]any{"tool": name, "arguments": args})
	key := identity.RandomToken()
	if row.Permission == "workspace.write" {
		key = localCheckpointKey("wechat-project-write", g.event, request)
	}
	invocation := pluginhost.Invocation{Account: g.home.FishID, Thread: localCheckpointKey(g.home.Directory), Requester: localCheckpointKey(t.trace.Sender),
		Purpose: "wechat-project", RequestKey: key, SourceVersions: map[string]int{g.event: g.eventRevision}, Authorization: g.version}
	p := &wechatProjectPolicy{t: t, g: g, row: row, invocation: invocation, args: encoded, request: request, global: global}
	controller := g.host.controller
	if err := controller.EnsureStarted(ctx, projectplugin.ID, g.installed.Revision); err != nil {
		return "", err
	}
	call, err := controller.Invoke(ctx, pluginruntime.CallRequest{Plugin: projectplugin.ID, Capability: projectplugin.Capability(row.Permission), Context: invocation, Arguments: request}, p)
	if err != nil {
		return "", err
	}
	if call.Job.State != "completed" {
		return "", errors.New("项目工具未取得可验证回执，请先检查原文件，勿自动重试写入")
	}
	private, err := g.host.store.PrivateJobResult(ctx, call.Job, func(ctx context.Context, j pluginhost.Job) error { return p.Check(ctx, j, pluginhost.Capability{}) })
	if err != nil {
		return "", err
	}
	var obs wechatProjectObservation
	if strictjson.DecodeKnownFields(private, &obs) != nil || g.check(ctx, t) != nil {
		return "", errWechatProject
	}
	t.projectUsed = g
	if obs.Error != "" {
		return "", errors.New(obs.Error)
	}
	return string(obs.Value), nil
}
