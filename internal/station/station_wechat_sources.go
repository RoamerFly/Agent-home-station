package station

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/projectplugin"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/workspacefs"
)

// Only the authenticated settings page needs to see these names. The grant
// stores an opaque binding which changes on rebind or thread reauthorization.
type wechatSourceTarget struct {
	Account string `json:"account"`
	Thread  string `json:"thread"`
	Binding string `json:"source_binding"`
	Write   bool   `json:"write"`
}

func wechatSourceBinding(state stationWechatOwnerState, thread string, reply, read, write time.Time) string {
	return localCheckpointKey("wechat-source-v1", state.Account, state.Revision, state.Binding, thread, reply, read, write)
}

func (h *localChatService) wechatSourceTargets() []wechatSourceTarget {
	var targets []wechatSourceTarget
	if h.wechat == nil || h.home == nil {
		return nil
	}
	record, err := h.home.identity.Read()
	if err != nil || record.LocalOwner == nil || !record.LocalOwner.HomeAccess {
		return nil
	}
	for _, w := range h.wechat.appPowerWorkers() {
		w.ownerMu.Lock()
		state, err := loadStationWechatOwner(w, "")
		w.ownerMu.Unlock()
		b := state.Binding
		if err != nil || b == nil || state.Account == "" || wechatapp.ConnectionID(state.Account) != w.connectionID || b.Fish != record.FishID || b.Owner != record.LocalOwner.ID {
			continue
		}
		w.mu.Lock()
		policy := w.policy
		w.mu.Unlock()
		for thread, read := range policy.ProjectReadGrants {
			reply, write := policy.Grants[thread], policy.ProjectWriteGrants[thread]
			if reply.IsZero() || read.IsZero() || thread != b.Sender && !wechatapp.ValidGroup(thread) {
				continue
			}
			targets = append(targets, wechatSourceTarget{Account: state.Account, Thread: thread, Binding: wechatSourceBinding(state, thread, reply, read, write), Write: !write.IsZero()})
		}
	}
	slices.SortFunc(targets, func(a, b wechatSourceTarget) int {
		if v := strings.Compare(a.Account, b.Account); v != 0 {
			return v
		}
		return strings.Compare(a.Thread, b.Thread)
	})
	return targets
}

func (g *wechatProjectGrant) loadWechatSources(ctx context.Context, t *stationAttachmentTools, grants localToolGrants, state stationWechatOwnerState, stamp time.Time) {
	s, thread := t.projectScope, t.trace.Thread
	binding := wechatSourceBinding(state, thread, s.reply[thread], s.read[thread], s.write[thread])
	canWrite := slices.ContainsFunc(g.tools, func(tool projectplugin.Tool) bool { return tool.Name == "server_write" })
	var effective []localSourceGrant
	for _, grant := range grants.Sources {
		if grant.Scope != "wechat" || grant.Binding != binding || grant.AppID != "" {
			continue
		}
		since, err := time.Parse(time.RFC3339Nano, grant.Since)
		if err != nil || stamp.Before(since) {
			continue
		}
		source, err := t.projects.verifiedSource(ctx, g.home.FishID, grant)
		if err != nil {
			continue
		}
		source.grant.Checkout = grant.Checkout && canWrite
		effective = append(effective, source.grant)
		g.sources = append(g.sources, source)
	}
	// A pending answer must also expire when a source plugin other than the
	// project adapter is paused, updated, or fails verification.
	if len(effective) > 0 {
		g.version = localCheckpointKey(g.version, effective)
	}
}

func (g *wechatProjectGrant) sourceDirectories(ops []string) []agenthost.Directory {
	var dirs []agenthost.Directory
	for _, s := range g.sources {
		id := s.grant.PluginID
		d := agenthost.Directory{ID: "installed." + id, PluginID: id, Source: "installed_tool", Path: s.dir, Version: s.pkg.Version, Digest: s.grant.Digest}
		for _, op := range ops {
			if op == "read" || op == "list" || op == "search" {
				d.Operations = append(d.Operations, op)
			}
		}
		if s.grant.Checkout {
			d.Operations = append(d.Operations, "checkout")
		}
		if len(d.Operations) > 0 {
			dirs = append(dirs, d)
		}
		if root, err := workspacefs.OpenPath(s.checkoutPath(g.home)); err == nil {
			root.Close()
			d.ID, d.Parent, d.Source, d.Path, d.Operations = "checkout."+id, "projects", "tool_checkout", s.checkoutPath(g.home), ops
			dirs = append(dirs, d)
		}
	}
	return dirs
}

func (g *wechatProjectGrant) readSource(ctx context.Context, name string, input localWorkspaceFileInput) (any, error) {
	for _, s := range g.sources {
		root := localWorkspaceGrant{Directory: s.dir}
		path, err := localWorkspacePath(root, input.Path)
		if err != nil || !filepath.IsAbs(path) {
			continue
		}
		raw, err := json.Marshal(input.hostInput(path))
		if err != nil {
			return nil, err
		}
		host := localWorkspaceFileHost(root)
		host.Config.Mode = "read"
		return host.ReadPackage(ctx, name, raw, "plugin.json", localCheckpointKey(g.version, s.grant), s.pkg.Files)
	}
	return nil, agenthost.ErrPathOutsideRoots
}

func (t *stationAttachmentTools) checkoutWechatSource(ctx context.Context, g *wechatProjectGrant, raw json.RawMessage) (string, error) {
	var in struct {
		ID     string `json:"plugin_id"`
		Digest string `json:"package_digest"`
	}
	if strictjson.DecodeKnownFields(raw, &in) != nil {
		return "", errWechatProject
	}
	for _, s := range g.sources {
		if !s.grant.Checkout || s.grant.PluginID != in.ID || s.grant.Digest != in.Digest {
			continue
		}
		release := t.projects.markActive(in.ID)
		defer release()
		value, err := s.publish(ctx, g.home, func(publish func() error) error {
			t.projects.update.Lock()
			defer t.projects.update.Unlock()
			if err := g.check(ctx, t); err != nil {
				return err
			}
			return g.withWrite(ctx, t, publish)
		})
		if err != nil || g.check(ctx, t) != nil {
			return "", errWechatProject
		}
		t.projectUsed = g
		return value, nil
	}
	return "", errWechatProject
}
