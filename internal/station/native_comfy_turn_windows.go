package station

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"

	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbench/projectbridge"
)

// A foreground turn and the owner approval are both required. The ticket
// namespace deliberately survives another approval for the same identity.
// Original music and image jobs need no project access. Covers require project read access.
type nativeWorkflowTurn struct {
	kind         workshop
	reference    func(context.Context, bool) *portablebridge.Input
	grant        nativeComfyGrant
	trace, scope string
	media, used  bool
	ordinal      int
	valid        func(context.Context) bool
	writer       func(context.Context) portablebridge.Save
}

func (w *nativeWorkflowTurn) name() string {
	if w.kind == musicWorkshop {
		return nativeMusicName
	}
	return nativeComfyName
}
func (t *localToolSet) bindLocalWorkflow(w *nativeWorkflowTurn) {
	w.trace = t.traceID
	w.scope = localCheckpointKey(w.grant.Owner, w.grant.Caller, t.threadID)
	w.media = t.grants.Media
	w.valid = func(c context.Context) bool {
		return t.traceID == w.trace && t.grants.Media == w.media && (t.modelGuard == nil || t.modelGuard(c) == nil)
	}
	w.reference = func(c context.Context, open bool) *portablebridge.Input {
		if w.kind != musicWorkshop || t.projectPaused() {
			return nil
		}
		access, _, e := t.nativeAccess(c)
		if e != nil {
			return nil
		}
		n := t.native
		if open {
			n.used = true
		}
		return &portablebridge.Input{Access: access, Version: n.approval.Targets[n.caller], Root: "projects", Validate: t.validateNativeProject}
	}
	w.writer = func(c context.Context) portablebridge.Save {
		if !t.nativeWritable() || !slices.Contains(t.native.approval.Writes[t.native.caller], "server_write") || t.projectPaused() {
			return nil
		}
		if _, _, e := t.nativeAccess(c); e != nil {
			return nil
		}
		return t.productWriter(c, w.kind, workshopApproval{Revision: w.grant.Revision})
	}
}
func (t *stationAttachmentTools) bindWechatWorkflow(ctx context.Context, w *nativeWorkflowTurn) {
	proof, e := t.ownerMessage(ctx)
	if e != nil || t.projectScope.grants == nil {
		return
	}
	grants, e := t.projectScope.grants.load()
	if e != nil {
		return
	}
	in := t.trace
	w.trace = in.TraceID
	w.scope = localCheckpointKey(w.grant.Owner, "wechat", in.Account, in.Sender, in.Thread, proof.state.Revision, t.crossConnection)
	w.media = grants.Media
	w.valid = func(c context.Context) bool {
		if t.projectScope == nil || t.projectScope.grants == nil || t.trace.Sender != in.Sender {
			return false
		}
		current, e := t.projectScope.grants.load()
		return e == nil && current.equal(grants)
	}
	w.writer = func(c context.Context) portablebridge.Save { return t.wechatWorkflowWriter(c, w) }
	w.reference = func(c context.Context, open bool) *portablebridge.Input {
		if w.kind != musicWorkshop {
			return nil
		}
		g, e := t.wechatFiles(c)
		if e != nil || g.pin == "" || g.pin != t.fileTurn.listed || !g.Allows("server_read") {
			return nil
		}
		check := func(ctx context.Context) error {
			if t.wechatFileStamp(ctx) != g.pin || t.fileTurn.listed != g.pin {
				return errWechatProject
			}
			return nil
		}
		if open {
			if g.bind(c, t.projects, check) != nil {
				return nil
			}
			t.fileTurn.used = g.pin
		}
		return &portablebridge.Input{Access: g.Access("wechat"), Version: g.Authorization, Root: "work", Validate: check}
	}
}
func (r *readerTurn) checkWorkflow(ctx context.Context, w *nativeWorkflowTurn, full bool) error {
	if r == nil || w == nil || ctx.Err() != nil {
		return comfybridge.ErrAccess
	}
	if w.trace == "" || w.scope == "" || w.valid == nil || !r.live(ctx) || !w.valid(ctx) {
		return comfybridge.ErrAccess
	}
	g, e := r.host.readComfyGrant(w.kind, r.caller)
	if e != nil || g.Revision != w.grant.Revision || g.Owner != w.grant.Owner || g.Approved.Stamp() != w.grant.Approved.Stamp() || g.Approved.Backend.Verify() != nil {
		return comfybridge.ErrAccess
	}
	if full {
		if !g.Approved.Matches(r.host.options.CatalogDirectory, true) || r.host.readerBinding(g.Approved.Tool) != g.Owner {
			return comfybridge.ErrAccess
		}
	}
	return nil
}
func (r *readerTurn) appendWorkflow(ctx context.Context, w *nativeWorkflowTurn, tools []mcptools.Tool) []mcptools.Tool {
	if r.checkWorkflow(ctx, w, true) != nil {
		return tools
	}
	tool := comfybridge.JobsTool()
	if w.media {
		tool = w.grant.Approved.SessionTool(r.host.options.CatalogDirectory, w.reference(ctx, false) != nil, w.writer(ctx) != nil)
	}
	tool.Name = w.name()
	return append(tools, tool)
}
func (r *readerTurn) callWorkflow(ctx context.Context, w *nativeWorkflowTurn, raw json.RawMessage) (string, error) {
	if e := r.checkWorkflow(ctx, w, true); e != nil {
		return "", e
	}
	var in *portablebridge.Input
	var save portablebridge.Save
	if !comfybridge.JobAction(raw) {
		if !w.media {
			return "", comfybridge.ErrAccess
		}
		save = w.writer(ctx)
		if w.kind == musicWorkshop {
			var q struct{ Action, Workflow string }
			if json.Unmarshal(raw, &q) != nil {
				return "", comfybridge.ErrAccess
			}
			if q.Action == "list" || (q.Action == "plan" || q.Action == "run") && q.Workflow == "cover" {
				in = w.reference(ctx, q.Action != "list")
			}
		}
	}
	w.used = true
	w.ordinal++
	release := r.host.markActive(w.kind.id)
	defer release()
	stem := "comfy-jobs-"
	if w.kind == musicWorkshop {
		stem = "yue-jobs-"
	}
	path := filepath.Join(stationAuthorityDir(r.host.home.dataDir), stem+w.scope+".bin")
	key := localCheckpointKey(w.scope, w.trace, w.ordinal)
	check := func(c context.Context) error {
		if in != nil && in.Validate(c) != nil {
			return errDirectoryDenied
		}
		return r.checkWorkflow(c, w, true)
	}
	watch := func(c context.Context) error { return r.checkWorkflow(c, w, false) }
	return w.grant.Approved.InvokeWithInput(ctx, r.host.options.CatalogDirectory, key, raw, comfybridge.PrivateLedger(path), check, watch, save, in)
}

func (t *stationAttachmentTools) wechatWorkflowWriter(ctx context.Context, w *nativeWorkflowTurn) portablebridge.Save {
	g, e := t.wechatFiles(ctx)
	if e != nil || g.pin == "" || g.pin != t.fileTurn.listed || !g.Allows("server_write") {
		return nil
	}
	return func(path string, src io.Reader, size int64, digest string) (string, error) {
		s := t.projects
		release := s.markActive(projecttask.ID)
		defer release()
		tools := s.options.CatalogDirectory
		prog, catalog, e := projectbridge.Discover(tools)
		if e != nil || prog != g.Program {
			return "", errWechatProject
		}
		check := func(c context.Context) error {
			if t.wechatFileStamp(c) != g.pin || t.fileTurn.listed != g.pin {
				return errWechatProject
			}
			return t.readers.checkWorkflow(c, w, true)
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
		return g.CreateProduct(ctx, "wechat", tools, catalog, t.trace.TraceID, t.fileTurn.ordinal, path, src, size, digest, check, log)
	}
}
