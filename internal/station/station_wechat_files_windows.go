package station

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbench/projectbridge"
	"wechat-bot/internal/workspacefs"
)

func wechatFileRight(op string) bool {
	return projectbridge.IsWrite(op) && projectbridge.Operation(stationRight("0.1.21", op)) == op
}

type wechatFiles struct {
	projectbridge.Chat
	owner, dir, pin string
}

// A package approval alone never grants a conversation. Reconstruct the
// effective rights from the live owner, message and per-thread policy.
func (t *stationAttachmentTools) wechatFiles(ctx context.Context) (*wechatFiles, error) {
	s := t.projects
	in := t.trace
	if s == nil || t.projectScope == nil || in.Channel != "wechat" || in.OriginThread != "" || in.RecoveryPrivacy != nil || in.ReplayNonce != "" || in.SilentExecution || ctx.Err() != nil {
		return nil, errWechatProject
	}
	a, e := s.readProjectApproval()
	if e != nil || a.WechatSince == "" || a.Targets["wechat"] != a.WechatSince {
		return nil, errWechatProject
	}
	since, e := time.Parse(time.RFC3339Nano, a.WechatSince)
	sent, err := time.Parse(time.RFC3339Nano, in.MessageTime)
	if e != nil || err != nil || !sent.After(since) {
		return nil, errWechatProject
	}
	g, e := t.wechatFileGrant(ctx, true)
	if e != nil {
		return nil, e
	}
	_, owner := s.projectOwner()
	if owner == "" || owner != a.Owner {
		return nil, errWechatProject
	}
	build, path := s.currentProjectBuild()
	if build == nil || *build != a.Build {
		return nil, errWechatProject
	}
	ops := []string{"list", "read", "search"}
	if t.scopeAllowed(in, t.projectScope.write) {
		for _, op := range a.Writes["wechat"] {
			if !wechatFileRight(op) || !build.permits(op) {
				return nil, errWechatProject
			}
			ops = append(ops, stationRight(build.Version, op))
		}
	}
	id := localCheckpointKey("station-wechat-work-v1", a.Revision, owner, g.version, ops)
	p := &wechatFiles{owner: owner, dir: filepath.Join(g.home.Directory, "projects"), pin: localCheckpointKey(id, g.event, g.eventRevision, *build)}
	p.ID, p.Ops = id, ops
	p.State = filepath.Join(stationAuthorityDir(s.home.dataDir), "wechat-files", id)
	p.Program = projectbridge.Program{Path: path, Descriptor: build.Manifest, SHA256: build.Binary, Version: build.Version}
	return p, nil
}

func (t *stationAttachmentTools) wechatFileStamp(ctx context.Context) string {
	g, e := t.wechatFiles(ctx)
	if e != nil {
		return ""
	}
	return g.pin
}

func (t *stationAttachmentTools) listWechatFiles(ctx context.Context) []mcptools.Tool {
	g, e := t.wechatFiles(ctx)
	if e != nil || t.fileTurn.listed != "" && t.fileTurn.listed != g.pin {
		return nil
	}
	t.fileTurn.listed = g.pin
	rows := g.Tools()
	for i := range rows {
		rows[i].Name = wechatFilePrefix + strings.TrimPrefix(rows[i].Name, "server_")
		rows[i].Description = "仅本微信会话的 projects 子目录。" + strings.ReplaceAll(rows[i].Description, "server_read", wechatFilePrefix+"read")
	}
	return rows
}

// Lazily bind an immutable conversation root. A changed or removed directory
// under an existing grant must not silently become a new delegation.
func (g *wechatFiles) bind(ctx context.Context, s *localProjectTools, check func(context.Context) error) error {
	unlock, e := hostfile.Lock(s.approvalPath() + ".lock")
	if e != nil {
		return errWechatProject
	}
	defer unlock()
	if check(ctx) != nil {
		return errWechatProject
	}
	access := g.Access("wechat")
	if _, e = os.Lstat(g.State); errors.Is(e, os.ErrNotExist) {
		root, e := workspacefs.EnsurePath(g.dir)
		if e != nil {
			return errWechatProject
		}
		defer root.Close()
		owner := projecttask.Access{Caller: "local-owner", State: g.State}
		if owner.Change("work", g.dir, slices.Clone(g.Ops), false) != nil || access.Change("work", "", slices.Clone(g.Ops), false) != nil {
			return errWechatProject
		}
	} else if e != nil {
		return errWechatProject
	}
	probe := access.Query(ctx, tooltask.Request{Protocol: tooltask.Protocol, Caller: "wechat", TaskID: "check", Tool: projecttask.ID, Action: "query", Operation: "server_status", Parameters: json.RawMessage("{}")})
	page, ok := probe.Result.(agenthost.DirectoryPage)
	if !ok || probe.State != "completed" || probe.Authorization == "" || len(page.Directories) != 1 || page.Directories[0].ID != "work" || !slices.Equal(page.Directories[0].Operations, g.Ops) {
		return errWechatProject
	}
	g.Authorization = probe.Authorization
	return nil
}

func (t *stationAttachmentTools) callWechatFile(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	g, e := t.wechatFiles(ctx)
	op := "server_" + strings.TrimPrefix(name, wechatFilePrefix)
	if e != nil || g.pin != t.fileTurn.listed || !g.Allows(op) {
		return "", errWechatProject
	}
	s := t.projects
	release := s.markActive(projecttask.ID)
	defer release()
	tools := s.options.CatalogDirectory
	program, catalog, e := projectbridge.Discover(tools)
	if e != nil || !strings.EqualFold(program.Path, g.Program.Path) || program.Descriptor != g.Program.Descriptor || !strings.EqualFold(program.SHA256, g.Program.SHA256) || program.Version != g.Program.Version {
		return "", errWechatProject
	}
	check := func(c context.Context) error {
		if t.wechatFileStamp(c) != g.pin {
			return errWechatProject
		}
		return nil
	}
	if e = g.bind(ctx, s, check); e != nil {
		return "", e
	}
	t.fileTurn.used = g.pin
	t.fileTurn.ordinal++
	log := func(req tooltask.Request, receipt *tooltask.Receipt) error {
		_, e := s.wechatProjectHistory(g.owner, g.dir, &req, receipt)
		return e
	}
	return g.Invoke(ctx, "wechat", tools, catalog, t.trace.TraceID, t.fileTurn.ordinal, op, raw, check, log)
}

type wechatProjectEntry struct {
	Root   string    `json:"root"`
	Time   time.Time `json:"time"`
	Task   string    `json:"task"`
	Op     string    `json:"operation"`
	Path   string    `json:"path"`
	Source string    `json:"source,omitempty"`
	State  string    `json:"state"`
}

// Reserve a write before starting the executable. Keep task identifiers and
// relative paths for the local owner, never incoming messages or file bodies.
func (s *localProjectTools) wechatProjectHistory(owner, dir string, req *tooltask.Request, receipt *tooltask.Receipt) ([]wechatProjectEntry, error) {
	path := filepath.Join(stationAuthorityDir(s.home.dataDir), "wechat-writes-"+localCheckpointKey(owner)+".json")
	if req == nil {
		if _, e := os.Stat(path); errors.Is(e, os.ErrNotExist) {
			return nil, nil
		}
	}
	unlock, e := hostfile.Lock(path + ".lock")
	if e != nil {
		return nil, e
	}
	defer unlock()
	var rows []wechatProjectEntry
	data, e := os.ReadFile(path)
	if !errors.Is(e, os.ErrNotExist) && (e != nil || tooltask.Decode(data, &rows) != nil) {
		return nil, errWechatProject
	}
	if req == nil {
		return rows, nil
	}
	var args struct{ Path, Source string }
	rel, e := filepath.Rel(s.home.root, dir)
	if e != nil || !filepath.IsLocal(rel) || json.Unmarshal(req.Parameters, &args) != nil || !filepath.IsLocal(args.Path) || args.Source != "" && !filepath.IsLocal(args.Source) {
		return nil, errWechatProject
	}
	i := slices.IndexFunc(rows, func(v wechatProjectEntry) bool { return v.Task == req.TaskID })
	if i < 0 {
		if receipt != nil {
			return nil, errWechatProject
		}
		i = len(rows)
		rows = append(rows, wechatProjectEntry{Root: filepath.ToSlash(rel), Time: time.Now().UTC(), Task: req.TaskID, Op: req.Operation, Path: args.Path, Source: args.Source, State: "pending"})
	}
	r := &rows[i]
	if r.Root != filepath.ToSlash(rel) || r.Op != req.Operation || r.Path != args.Path || r.Source != args.Source {
		return nil, errWechatProject
	}
	if receipt != nil && r.State != "completed" {
		r.State = receipt.State
	}
	data, e = json.Marshal(rows)
	if e != nil || hostfile.WritePrivate(path, data) != nil {
		return nil, errWechatProject
	}
	return rows, nil
}
