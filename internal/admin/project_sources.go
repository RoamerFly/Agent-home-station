package admin

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"

	"wechat-bot/internal/agenthost"
)

// The legacy adapter already grants workspace creators a verified conversation
// copy. Only a privileged direct chat with that same permission may inspect
// actual installation paths. Never mount those paths in a process sandbox.
func (p *projectPluginPolicy) sourceScope() bool {
	in := p.p.trace
	return p.admin == nil && p.p.privileged() && in.Channel == "wechat" && !in.IsGroup && in.Sender == in.Thread && !in.HistoricalReview && !in.SourceOnlyContext && !in.BackgroundResult && !in.ConversationDelivery
}

func (p *projectPluginPolicy) pinSources(ctx context.Context) error {
	if !slices.Contains([]string{"status", "list", "read", "search"}, p.tool.Operation) {
		return nil
	}
	var in struct {
		Path     string `json:"path"`
		Global   bool   `json:"global"`
		FishHome bool   `json:"fish_home"`
	}
	if json.Unmarshal(p.request.Arguments, &in) != nil || in.Global || in.FishHome {
		return nil
	}
	status := p.tool.Operation == "status"
	direct := p.sourceScope() && p.p.projectCheckoutPluginAllowed(ctx)
	if !status && (!direct || !filepath.IsAbs(in.Path)) {
		return nil
	}
	items, err := p.store.List(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.Removed || !item.Enabled {
			continue
		}
		dir, err := p.store.PackageDirectory(item.Digest)
		if err != nil || !status && !pathWithin(dir, in.Path) {
			continue
		}
		if status {
			p.copies = append(p.copies, item)
		}
		if !direct {
			continue
		}
		root, err := verifiedCheckoutSource(p.store, item)
		if err != nil {
			continue
		}
		root.Close()
		p.sources = append(p.sources, item)
	}
	return nil
}

func (p *projectPluginPolicy) checkSources(ctx context.Context) error {
	if len(p.sources) == 0 {
		return nil
	}
	if !p.sourceScope() || !p.p.projectCheckoutPluginAllowed(ctx) {
		return errors.New("project_source_access_changed")
	}
	for _, pin := range p.sources {
		item, err := p.store.Installed(ctx, pin.Package.ID)
		if err != nil || item.Removed || !item.Enabled || pin.Revision != item.Revision || pin.Digest != item.Digest {
			return errors.New("project_source_version_changed")
		}
	}
	return nil
}

func (p *projectPluginPolicy) appendSources(dirs []agenthost.Directory, read, write []string, scope string) ([]agenthost.Directory, string) {
	x := p.p.executionContext()
	for _, item := range p.sources {
		path, _ := p.store.PackageDirectory(item.Digest)
		id := item.Package.ID
		dirs = append(dirs, agenthost.Directory{ID: "installed." + id, Path: path, Source: "installed_tool", Operations: append(slices.Clone(read), "checkout"), PluginID: id, Version: item.Package.Version, Digest: item.Digest})
		scope = agentID(scope, id, item.Digest, strconv.Itoa(item.Revision))
	}
	for _, item := range p.copies {
		name, err := checkoutPluginDirectory(item.Package.ID, item.Digest)
		if err != nil {
			continue
		}
		path := filepath.Join(x.Conversation, "tool-sources", name)
		if !validProjectDirectory(path) {
			continue
		}
		id := item.Package.ID
		dirs = append(dirs, agenthost.Directory{ID: "checkout." + id, Parent: "wechat_conversation." + agentID(x.Account, x.OriginThread, "wechat_conversation", x.Conversation), Path: path, Source: "tool_checkout", Operations: write, PluginID: id, Version: item.Package.Version, Digest: item.Digest})
	}
	return dirs, scope
}

func (p *projectPluginPolicy) readSource(ctx context.Context, cfg agenthost.Config) (any, error) {
	if len(p.sources) != 1 || p.checkSources(ctx) != nil {
		return nil, agenthost.ErrPathOutsideRoots
	}
	item := p.sources[0]
	root, err := verifiedCheckoutSource(p.store, item)
	if err != nil {
		return nil, agenthost.ErrPathOutsideRoots
	}
	root.Close()
	// A root opened through its parent may report just the last component.
	// Use the same canonical absolute path that server_status returned.
	path, err := p.store.PackageDirectory(item.Digest)
	if err != nil {
		return nil, agenthost.ErrPathOutsideRoots
	}
	cfg.Mode, cfg.Roots, cfg.Isolation, cfg.Windows = "read", []string{path}, nil, nil
	scope := agentID("wechat-source", p.p.trace.Account, p.p.trace.Sender, p.p.trace.Thread, item.Digest, strconv.Itoa(item.Revision), strconv.Itoa(p.installed.Revision), strconv.Itoa(p.p.manager.agent.config().Revision))
	value, err := (agenthost.Host{Config: cfg}).ReadPackage(ctx, p.request.Tool, p.request.Arguments, "plugin.json", scope, item.Package.Files)
	if err != nil {
		return nil, err
	}
	check, err := verifiedCheckoutSource(p.store, item)
	if err != nil {
		return nil, agenthost.ErrPathOutsideRoots
	}
	check.Close()
	return value, p.checkSources(ctx)
}
