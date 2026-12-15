package station

import (
	"context"
	"encoding/json"
	"time"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/publicbridge"
)

var readerWorkshops = map[string]workshop{
	"web-search":   {"web-search", "public-web", ">=0.3.9 <0.4.0", "网络搜索"},
	"share-reader": {"share-reader", "public-share", ">=0.1.14 <0.2.0", "分享读取"},
}

func (k workshop) reader() bool { _, ok := readerWorkshops[k.id]; return ok }

func readerApproval(r publicbridge.Readers, kind workshop) portablebridge.Approval {
	if kind.id == "web-search" {
		return r.Web
	}
	return r.Share
}

func (s *localProjectTools) readerOwnerKey(kind workshop) string {
	readers, e := publicbridge.Discover(s.options.CatalogDirectory)
	if e != nil {
		return ""
	}
	return s.readerBinding(readerApproval(readers, kind))
}
func (s *localProjectTools) readerBinding(a portablebridge.Approval) string {
	if a.Descriptor == "" {
		return ""
	}
	record, e := s.home.identity.Read()
	if e != nil || record.LocalOwner == nil || !record.LocalOwner.HomeAccess {
		return ""
	}
	return localCheckpointKey("station-public-reader", record.FishID, record.LocalOwner.ID, record.LocalOwner.Revision, a)
}

type readerTurn struct {
	external  *registeredTurn
	workflows []*nativeWorkflowTurn
	host      *localProjectTools
	caller    string
	grants    map[string]workshopApproval
	used      map[string]bool
	live      func(context.Context) bool
}

func (s *localProjectTools) readerTurn(caller string, sent time.Time, live func(context.Context) bool) *readerTurn {
	if s == nil || sent.IsZero() || live == nil {
		return nil
	}
	r := &readerTurn{host: s, caller: caller, grants: map[string]workshopApproval{}, used: map[string]bool{}, live: live}
	for id, kind := range readerWorkshops {
		grant, e := s.readWorkshopApproval(kind, caller)
		since, err := time.Parse(time.RFC3339Nano, grant.Since)
		if e == nil && err == nil && grant.Manifest != "" && sent.After(since) {
			r.grants[id] = grant
		}
	}
	for _, kind := range []workshop{comfyWorkshop, musicWorkshop} {
		if g, e := s.readComfyGrant(kind, caller); e == nil && g.Owner != "" && !g.Since.IsZero() && sent.After(g.Since) {
			r.workflows = append(r.workflows, &nativeWorkflowTurn{grant: g, kind: kind})
		}
	}
	if g, e := s.readExternal(caller); e == nil && g.Owner != "" && !g.Since.IsZero() && sent.After(g.Since) {
		r.external = &registeredTurn{grant: g}
	}
	if len(r.grants) == 0 && len(r.workflows) == 0 && r.external == nil {
		return nil
	}
	return r
}
func (t *localToolSet) bindReaders(active func() bool) {
	if t.inspectOnly || t.publicUseOnly || t.access == nil || t.projectTools == nil || active == nil || t.run == nil || !t.run.Tracked {
		return
	}
	caller := projectCaller(t.creatorApp)
	if caller == "wechat" {
		return
	}
	t.readers = t.projectTools.readerTurn(caller, t.requestTime, func(ctx context.Context) bool {
		if !active() || !t.currentDirectoryCaller(ctx) || projectCaller(t.creatorApp) != caller {
			return false
		}
		record, e := t.projectTools.home.identity.Read()
		return e == nil && record.LocalOwner != nil && record.LocalOwner.HomeAccess && record.LocalOwner.Revision == t.homeRevision && t.access.matches(record.FishID, record.LocalOwner.ID)
	})
	if t.readers != nil {
		if x := t.readers.external; x != nil {
			x.trace = t.traceID
			x.scope = localCheckpointKey(x.grant.Owner, caller, t.threadID)
		}
		for _, w := range t.readers.workflows {
			t.bindLocalWorkflow(w)
		}
	}
}
func (t *stationAttachmentTools) bindReaders(ctx context.Context) {
	in := t.trace
	if t.projects == nil || in.IsGroup || in.OriginThread != "" || in.RecoveryPrivacy != nil || in.ReplayNonce != "" || in.SilentExecution {
		return
	}
	sent, _ := time.Parse(time.RFC3339Nano, in.MessageTime)
	var stamp string
	r := t.projects.readerTurn("wechat", sent, func(ctx context.Context) bool {
		proof, e := t.ownerMessage(ctx)
		if e != nil || t.trace.TraceID != in.TraceID || t.trace.Thread != in.Thread || t.trace.Account != in.Account {
			return false
		}
		key := localCheckpointKey(proof.event, proof.eventRevision, proof.state.Revision, proof.revision)
		if stamp == "" {
			stamp = key
		}
		return stamp == key
	})
	if r != nil && r.live(ctx) {
		t.readers = r
		if x := r.external; x != nil {
			if proof, e := t.ownerMessage(ctx); e == nil && in.PrivateQuote == "" && in.TaskID == "" && !in.HistoricalReview && !in.BackgroundResult && !in.ReportOnly && !in.ConversationDelivery && !in.Preview && !in.Surf {
				x.trace = in.TraceID
				x.scope = localCheckpointKey(x.grant.Owner, "wechat", in.Account, in.Thread, in.Sender, proof.state.Revision, t.crossConnection)
			}
		}
		for _, w := range r.workflows {
			t.bindWechatWorkflow(ctx, w)
		}
	}
}
func (r *readerTurn) check(ctx context.Context, id string, full bool) (portablebridge.Approval, error) {
	if r == nil || ctx.Err() != nil || r.grants[id].Manifest == "" || !r.live(ctx) {
		return portablebridge.Approval{}, publicbridge.ErrAccess
	}
	kind := readerWorkshops[id]
	g, e := r.host.readWorkshopApproval(kind, r.caller)
	if e != nil || g != r.grants[id] {
		return portablebridge.Approval{}, publicbridge.ErrAccess
	}
	if !full {
		return portablebridge.Approval{}, nil
	}
	readers, e := publicbridge.Discover(r.host.options.CatalogDirectory)
	a := readerApproval(readers, kind)
	if e != nil || a.Descriptor != g.Manifest || a.Python != g.Python || r.host.readerBinding(a) != g.Project {
		return portablebridge.Approval{}, publicbridge.ErrAccess
	}
	return a, nil
}
func (r *readerTurn) validate(ctx context.Context) error {
	if r != nil {
		for _, w := range r.workflows {
			if !w.used {
				continue
			}
			if e := r.checkWorkflow(ctx, w, true); e != nil {
				return e
			}
		}
		if r.external != nil && r.external.used {
			if e := r.externalCheck(ctx); e != nil {
				return e
			}
		}
		for id := range r.used {
			if _, e := r.check(ctx, id, true); e != nil {
				return e
			}
		}
	}
	return nil
}
func (r *readerTurn) tools(ctx context.Context) []mcptools.Tool {
	if r == nil {
		return nil
	}
	web, _ := r.check(ctx, "web-search", true)
	share, _ := r.check(ctx, "share-reader", true)
	tools := (publicbridge.Readers{Web: web, Share: share}).Tools()
	if r.external != nil && r.externalCheck(ctx) == nil {
		t := r.external.grant.Approved.SessionTool(r.host.options.CatalogDirectory)
		t.Name = nativeExternalName
		tools = append(tools, t)
	}
	for _, w := range r.workflows {
		tools = r.appendWorkflow(ctx, w, tools)
	}
	return tools
}
func (r *readerTurn) call(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if name == nativeExternalName {
		return r.callExternal(ctx, raw)
	}
	if r != nil {
		for _, w := range r.workflows {
			if name == w.name() {
				return r.callWorkflow(ctx, w, raw)
			}
		}
	}
	id := "web-search"
	if name == nativeShareName {
		id = "share-reader"
	} else if name != nativeWebName {
		return "", publicbridge.ErrAccess
	}
	a, e := r.check(ctx, id, true)
	if e != nil {
		return "", e
	}
	var readers publicbridge.Readers
	if name == nativeShareName {
		readers.Share = a
	} else {
		readers.Web = a
	}
	r.used[id] = true
	guard := func(ctx context.Context) error { _, e := r.check(ctx, id, true); return e }
	watch := func(ctx context.Context) error { _, e := r.check(ctx, id, false); return e }
	return readers.Invoke(ctx, r.host.options.CatalogDirectory, name, raw, guard, watch)
}
