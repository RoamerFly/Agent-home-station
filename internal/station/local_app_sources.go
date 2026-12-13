package station

import (
	"context"
	"path/filepath"
	"slices"

	appcatalog "wechat-bot/connected-apps"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/mcptools"
)

const localAppCheckoutName = "project_checkout_app"

func localAppCheckoutTool() mcptools.Tool {
	return mcptools.NewTool(localAppCheckoutName, "按 server_status 返回的 app_id 和 package_digest 创建或重开当前工作区的应用开发副本。仅复制清单内的源码和应用工具。保留已有修改，不连接账号或更换运行程序。", `{"type":"object","properties":{"app_id":{"type":"string","enum":["bilibili","douyin","wechat"]},"package_digest":{"type":"string","minLength":64,"maxLength":64}},"required":["app_id","package_digest"],"additionalProperties":false}`)
}

func (g localSourceGrant) id() string {
	if g.AppID != "" {
		return g.AppID
	}
	return g.PluginID
}

func (g localSourceGrant) descriptor() string {
	if g.AppID != "" {
		return "app.json"
	}
	return "plugin.json"
}

func (g localSourceGrant) checkoutTool() string {
	if g.AppID != "" {
		return localAppCheckoutName
	}
	return localCheckoutName
}

// Registration is independent from the presence of a package and from the
// ability to sign in. Only approved local sources can be used before login.
func (h *localChatService) appSourceBinding(id, digest string) string {
	entry, ok := h.applications.Lookup(id)
	if !ok || !h.applicationEnabled(id) {
		return ""
	}
	record, err := h.home.identity.Read()
	if err != nil || record.LocalOwner == nil || !record.LocalOwner.HomeAccess {
		return ""
	}
	var power any
	switch id {
	case "bilibili":
		workbench := h.home.biliWorkbench
		if workbench == nil || workbench.app == nil {
			return ""
		}
		state, err := workbench.app.Power()
		if err != nil || !state.Enabled {
			return ""
		}
		power = state.Revision
	case "douyin":
		state, err := h.home.douyinRegistration()
		if err != nil || state.Paused || state.Detached {
			return ""
		}
		power = state.Revision
	case "wechat":
		if h.wechat == nil {
			return ""
		}
		var epochs []string
		for _, worker := range h.wechat.appPowerWorkers() {
			worker.mu.Lock()
			if worker.policy.SourceEpoch != "" {
				epochs = append(epochs, localCheckpointKey(worker.connectionID, worker.policy.SourceEpoch))
			}
			worker.mu.Unlock()
		}
		slices.Sort(epochs)
		power = epochs
	default:
		return ""
	}
	return localCheckpointKey("app-source-v1", record.FishID, record.LocalOwner.ID, entry.InstallationID, entry.Registration, id, digest, power)
}

func (h *localChatService) verifiedSource(ctx context.Context, fish string, g localSourceGrant) (localToolSource, error) {
	if g.AppID == "" {
		return h.projectTools.verifiedSource(ctx, fish, g)
	}
	if ctx.Err() != nil || g.Binding == "" || g.Scope != "main" && g.Scope != g.AppID || g.Binding != h.appSourceBinding(g.AppID, g.Digest) {
		return localToolSource{}, errSourceGrant
	}
	contract, dir, err := h.home.verifyAppSource(g.AppID)
	if err != nil || contract.Digest != g.Digest || ctx.Err() != nil {
		return localToolSource{}, errSourceGrant
	}
	// Use only the host-embedded descriptor and the paths named by it. WeChat
	// can also have a sibling native runtime which is never a source member.
	return localToolSource{grant: g, dir: dir, pkg: contract.Package}, nil
}

func (s localToolSource) appDirectories() []agenthost.Directory {
	g := s.grant
	d := agenthost.Directory{ID: "application." + g.AppID, AppID: g.AppID, Path: s.dir, Source: "application_package",
		Operations: []string{"list", "read", "search"}, Version: s.pkg.Version, Digest: g.Digest,
		EntryPoint: s.pkg.Runtime.Entrypoint, CapabilitiesFile: "capabilities.json"}
	adapter := d
	adapter.ID, adapter.Parent, adapter.Source, adapter.Path = d.ID+".adapter", d.ID, "application_adapter", filepath.Join(s.dir, "adapter")
	adapter.EntryPoint, adapter.CapabilitiesFile = "", ""
	return []agenthost.Directory{d, adapter}
}

// These editable copies already belong to the main home. Do not bind them
// to a live adapter, or include them in any creator's narrower workspace.
func (t *localToolSet) existingAppCopies(grant localWorkspaceGrant, id string, ops []string) []agenthost.Directory {
	if grant.AppID != "" {
		return nil
	}
	var dirs []agenthost.Directory
	for _, app := range appcatalog.IDs() {
		contract, err := appcatalog.Lookup(app)
		if err != nil {
			continue
		}
		if state, _ := t.access.home.appInstallState(contract); state != "installed" {
			continue
		}
		dirs = append(dirs, agenthost.Directory{ID: "owner-copy." + app, Parent: id, Path: filepath.Join(grant.Directory, "Connected Apps", app),
			Source: "owner_app_checkout", Operations: ops, AppID: app, Digest: contract.Digest, Version: contract.Package.Version})
	}
	return dirs
}
