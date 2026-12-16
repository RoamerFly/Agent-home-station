package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/packagecheckout"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workspacefs"
)

const localCheckoutName = "project_checkout_plugin"

var errSourceGrant = errors.New("工具源码授权或安装版本已变化，请刷新工具列表并重新核对")

// Approving a package for invocation never grants access to its source.
// Pin each consent to the installed revision, not the directory being scanned.
type localSourceGrant struct {
	Scope    string `json:"scope"`
	PluginID string `json:"plugin_id,omitempty"`
	AppID    string `json:"app_id,omitempty"`
	Binding  string `json:"source_binding,omitempty"`
	Since    string `json:"source_since,omitempty"`
	Digest   string `json:"package_digest"`
	Revision int    `json:"revision,omitempty"`
	Checkout bool   `json:"checkout"`
}

func validSourceGrants(grants []localSourceGrant) bool {
	seen := map[[3]string]bool{}
	for _, g := range grants {
		k := [3]string{g.Scope, g.PluginID, g.AppID}
		if g.Scope == "wechat" {
			if g.AppID != "" || len(g.Binding) != 64 {
				return false
			}
			k[2] = g.Binding
			if g.Since != "" {
				if _, err := time.Parse(time.RFC3339Nano, g.Since); err != nil {
					return false
				}
			}
		} else if g.Since != "" || g.Scope != "main" && g.Scope != "bilibili" && g.Scope != "douyin" {
			return false
		}
		if seen[k] {
			return false
		}
		if g.AppID != "" {
			if g.PluginID != "" || g.Revision != 0 || len(g.Binding) != 64 || !slices.Contains([]string{"wechat", "bilibili", "douyin"}, g.AppID) || g.Scope != "main" && g.Scope != g.AppID {
				return false
			}
		} else if g.Revision < 1 || g.Scope != "wechat" && g.Binding != "" {
			return false
		}
		if _, err := packagecheckout.PluginDirectory(g.id(), g.Digest); err != nil {
			return false
		}
		seen[k] = true
	}
	return true
}

func (h *localChatService) validateNewSources(ctx context.Context, in localToolGrants) error {
	if !validSourceGrants(in.Sources) {
		return errSourceGrant
	}
	old, err := h.grants.load()
	if err != nil {
		return err
	}
	for _, g := range in.Sources {
		// Revocation must also work after a package is removed or disabled.
		if slices.Contains(old.Sources, g) {
			continue
		}
		if g.Scope == "wechat" {
			if !slices.ContainsFunc(h.wechatSourceTargets(), func(target wechatSourceTarget) bool {
				return target.Binding == g.Binding && (!g.Checkout || target.Write)
			}) {
				return errSourceGrant
			}
		}
		if h.projectTools == nil {
			return errSourceGrant
		}
		record, err := h.home.identity.Read()
		if err != nil || record.LocalOwner == nil || !record.LocalOwner.HomeAccess {
			return errSourceGrant
		}
		if _, err = h.verifiedSource(ctx, record.FishID, g); err != nil {
			return errSourceGrant
		}
	}
	return nil
}

type localToolSource struct {
	grant localSourceGrant
	pkg   pluginhost.Package
	dir   string
}

// The directory is also used by the file host. Reject *all* non-members,
// including Python caches, extra directories and links, before and after I/O.
func (s *localProjectTools) verifiedSource(ctx context.Context, fish string, g localSourceGrant) (localToolSource, error) {
	host, err := s.forFish(fish)
	if err != nil {
		return localToolSource{}, errSourceGrant
	}
	item, err := host.store.Installed(ctx, g.PluginID)
	if err != nil || item.Removed || !item.Enabled || item.Package.ID != g.PluginID || item.Revision != g.Revision || item.Digest != g.Digest {
		return localToolSource{}, errSourceGrant
	}
	dir, err := host.store.PackageDirectory(item.Digest)
	if err != nil {
		return localToolSource{}, errSourceGrant
	}
	root, err := workspacefs.OpenPath(dir)
	if err != nil {
		return localToolSource{}, errSourceGrant
	}
	defer root.Close()
	if err := verifySourceTree(ctx, root, "plugin.json", item.Digest, item.Package); err != nil {
		return localToolSource{}, errSourceGrant
	}
	return localToolSource{grant: g, pkg: item.Package, dir: dir}, nil
}

func verifySourceTree(ctx context.Context, root *os.Root, manifest, manifestDigest string, pkg pluginhost.Package) error {
	dirs := map[string]bool{".": true}
	for file := range pkg.Files {
		if !packagecheckout.SafePath(file) || file == "." || file == manifest {
			return errSourceGrant
		}
		for parent := path.Dir(file); parent != "."; parent = path.Dir(parent) {
			dirs[parent] = true
		}
	}
	count := 0
	err := fs.WalkDir(workspacefs.FS(root), ".", func(name string, entry fs.DirEntry, e error) error {
		if e != nil || ctx.Err() != nil || entry.Type()&os.ModeSymlink != 0 {
			return errSourceGrant
		}
		if entry.IsDir() {
			if !dirs[name] {
				return errSourceGrant
			}
			d, err := workspacefs.OpenDirectory(root, filepath.FromSlash(name))
			if err != nil {
				return errSourceGrant
			}
			return d.Close()
		}
		digest := pkg.Files[name]
		if name == manifest {
			digest = manifestDigest
		}
		if digest == "" {
			return errSourceGrant
		}
		f, err := workspacefs.OpenRegular(root, filepath.FromSlash(name))
		if err != nil {
			return errSourceGrant
		}
		defer f.Close()
		if name == manifest {
			raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
			var descriptor pluginhost.Package
			if err != nil || len(raw) > 1<<20 || externalDigest(raw) != digest || json.Unmarshal(raw, &descriptor) != nil ||
				descriptor.ID != pkg.ID || descriptor.Version != pkg.Version || !maps.Equal(descriptor.Files, pkg.Files) {
				return errSourceGrant
			}
		} else {
			h := sha256.New()
			size, err := io.Copy(h, io.LimitReader(f, pluginhost.MaxExpandedBytes+1))
			if err != nil || size > pluginhost.MaxExpandedBytes || hex.EncodeToString(h.Sum(nil)) != digest {
				return errSourceGrant
			}
		}
		count++
		return nil
	})
	if err != nil || count != len(pkg.Files)+1 {
		return errSourceGrant
	}
	return ctx.Err()
}

func (t *localToolSet) sourceGrants() []localSourceGrant {
	if t.projectTools == nil || t.publicUseOnly {
		return nil
	}
	scope := t.creatorApp
	if scope == "" {
		scope = "main"
	}
	var out []localSourceGrant
	for _, g := range t.grants.Sources {
		if g.Scope == scope && g.Scope != "wechat" {
			out = append(out, g)
		}
	}
	return out
}

func (t *localToolSet) checkSourceEvidence(ctx context.Context) error {
	if len(t.sourceEvidence) > 0 {
		if _, err := t.fileGrant(ctx); err != nil {
			return err
		}
	}
	for _, g := range t.sourceEvidence {
		if _, err := t.publications.verifiedSource(ctx, t.access.fishID, g); err != nil {
			return errSourceGrant
		}
	}
	return nil
}
func (t *localToolSet) rememberSource(g localSourceGrant) {
	if !slices.Contains(t.sourceEvidence, g) {
		t.sourceEvidence = append(t.sourceEvidence, g)
	}
}

func (s localToolSource) checkoutPath(grant localWorkspaceGrant) string {
	name, _ := packagecheckout.PluginDirectory(s.grant.id(), s.grant.Digest)
	subdir := "tool-sources"
	if s.grant.AppID != "" {
		subdir = "app-sources"
	}
	return filepath.Join(grant.Directory, "projects", subdir, name)
}
func (t *localToolSet) sourceDirectories(ctx context.Context, grant localWorkspaceGrant, id string, ops []string) ([]agenthost.Directory, error) {
	dirs := t.existingAppCopies(grant, id, ops)
	for _, g := range t.sourceGrants() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		source, err := t.publications.verifiedSource(ctx, grant.FishID, g)
		if err != nil {
			continue
		}
		t.rememberSource(g)
		d := agenthost.Directory{ID: "installed." + g.PluginID, Path: source.dir, Source: "installed_tool", Operations: []string{"list", "read", "search"},
			PluginID: g.PluginID, Version: source.pkg.Version, Digest: g.Digest}
		entries := []agenthost.Directory{d}
		if g.AppID != "" {
			entries = source.appDirectories()
		}
		if g.Checkout && !t.inspectOnly && t.run != nil && t.run.Tracked {
			entries[0].Operations = append(entries[0].Operations, "checkout")
		}
		dirs = append(dirs, entries...)
		// A published checkout is an ordinary owner file tree. Never look for
		// siblings, or infer that the copy is still identical to the installation.
		if copyRoot, err := workspacefs.OpenPath(source.checkoutPath(grant)); err == nil {
			copyRoot.Close()
			d.ID, d.Parent, d.Source, d.Path, d.Operations = "checkout."+g.PluginID, id+".projects", "tool_checkout", source.checkoutPath(grant), ops
			if g.AppID != "" {
				d.ID, d.AppID, d.Source = "app-checkout."+g.AppID, g.AppID, "application_checkout"
			}
			dirs = append(dirs, d)
		}
	}
	return dirs, nil
}

func (t *localToolSet) readToolSource(ctx context.Context, grant localWorkspaceGrant, name string, in localWorkspaceFileInput) (string, error) {
	if name != "server_read" && name != "server_search" && name != "server_list" {
		return "", errDirectoryDenied
	}
	for _, g := range t.sourceGrants() {
		source, err := t.publications.verifiedSource(ctx, grant.FishID, g)
		if err != nil {
			continue
		}
		file, err := localWorkspacePath(localWorkspaceGrant{Directory: source.dir}, in.Path)
		if err != nil {
			continue
		}
		host := localWorkspaceFileHost(localWorkspaceGrant{Directory: source.dir})
		host.Config.Mode = "read"
		raw, err := json.Marshal(in.hostInput(file))
		if err != nil {
			return "", err
		}
		scope := localCheckpointKey(localFileCheckpointGrant(grant), t.grants.Revision, g)
		value, callErr := host.ReadPackage(ctx, name, raw, g.descriptor(), scope, source.pkg.Files)
		if _, err = t.publications.verifiedSource(ctx, grant.FishID, g); err != nil {
			return "", errSourceGrant
		}
		t.rememberSource(g)
		if callErr != nil {
			return "", callErr
		}
		return localProcessJSON(value)
	}
	return "", errDirectoryDenied
}

func localCheckoutTool() mcptools.Tool {
	return mcptools.NewTool(localCheckoutName, "将 server_status 中允许 checkout 的已安装工具按清单摘要复制到当前工作区。只读原包，复用已有副本并保留修改。用 server_read 和 server_edit 检查和修改副本。", `{"type":"object","properties":{"plugin_id":{"type":"string","minLength":1},"package_digest":{"type":"string","minLength":64,"maxLength":64}},"required":["plugin_id","package_digest"],"additionalProperties":false}`)
}

func (t *localToolSet) canCheckout(ctx context.Context, grant localWorkspaceGrant, name string) bool {
	if t.run == nil || !t.run.Tracked || t.inspectOnly {
		return false
	}
	for _, g := range t.sourceGrants() {
		if g.Checkout && g.checkoutTool() == name {
			if _, err := t.publications.verifiedSource(ctx, grant.FishID, g); err == nil {
				return true
			}
		}
	}
	return false
}

func (t *localToolSet) checkoutSource(ctx context.Context, grant localWorkspaceGrant, name string, raw json.RawMessage) (string, error) {
	var in struct {
		ID     string `json:"plugin_id"`
		AppID  string `json:"app_id"`
		Digest string `json:"package_digest"`
	}
	if t.run == nil || !t.run.Tracked || strictLocalMemoryDecode(raw, &in) != nil {
		return "", errSourceGrant
	}
	for _, g := range t.sourceGrants() {
		if g.checkoutTool() != name || g.PluginID != in.ID || g.AppID != in.AppID || g.Digest != in.Digest || !g.Checkout {
			continue
		}
		source, err := t.publications.verifiedSource(ctx, grant.FishID, g)
		if err != nil {
			return "", errSourceGrant
		}
		t.rememberSource(g)
		op := companion.LocalToolCheckpoint{Tool: name, Grant: localCheckpointKey(grant, g, t.grants.Revision), Target: g.id(),
			Key: localCheckpointKey(name, g.id(), g.Digest)}
		value, err := t.dispatchCheckpointed(ctx, op, grant, func() (string, string, error) {
			result, err := t.publishCheckout(ctx, grant, source)
			return result, result, err
		})
		if err != nil {
			return "", err
		}
		if err = t.checkSourceEvidence(ctx); err != nil {
			return "", err
		}
		return value, nil
	}
	return "", errSourceGrant
}

func (t *localToolSet) publishCheckout(ctx context.Context, grant localWorkspaceGrant, s localToolSource) (string, error) {
	if s.grant.AppID == "" {
		release := t.projectTools.markActive(s.grant.PluginID)
		defer release()
	}
	return s.publish(ctx, grant, func(write func() error) error {
		if s.grant.AppID != "" {
			t.access.home.appInstallMu.Lock()
			defer t.access.home.appInstallMu.Unlock()
		} else {
			t.projectTools.update.Lock()
			defer t.projectTools.update.Unlock()
		}
		if _, err := t.publications.verifiedSource(ctx, grant.FishID, s.grant); err != nil {
			return errSourceGrant
		}
		return t.files.withFileGrant(ctx, grant, write)
	})
}

// Both entry points stage the same verified, versioned tree. The caller must
// recheck its live authority under its own locks at the point of publication.
func (s localToolSource) publish(ctx context.Context, grant localWorkspaceGrant, guard func(func() error) error) (string, error) {
	dest := s.checkoutPath(grant)
	name := filepath.Base(dest)
	parent, err := workspacefs.EnsurePath(filepath.Dir(dest))
	if err != nil {
		return "", errDirectoryDenied
	}
	defer parent.Close()
	reply := func(state string, total int64) (string, error) {
		result := map[string]any{"plugin_id": s.grant.PluginID, "package_digest": s.grant.Digest, "version": s.pkg.Version, "path": dest, "state": state}
		if s.grant.AppID != "" {
			delete(result, "plugin_id")
			result["app_id"] = s.grant.AppID
		}
		if state == "created" {
			result["files"], result["bytes"] = len(s.pkg.Files)+1, total
		}
		return localProcessJSON(result)
	}
	if exists, e := packagecheckout.ExistingDirectory(parent, name); e != nil {
		return "", errDirectoryDenied
	} else if exists {
		return reply("existing", 0)
	}
	root, err := workspacefs.OpenPath(s.dir)
	if err != nil {
		return "", errSourceGrant
	}
	defer root.Close()
	tmp, stage, err := packagecheckout.NewStage(parent)
	if err != nil {
		return "", errDirectoryDenied
	}
	defer func() {
		if tmp != "" {
			_ = parent.RemoveAll(tmp)
		}
	}()
	defer stage.Close()
	total, err := packagecheckout.CopySource(ctx, root, stage, s.grant.descriptor(), s.grant.Digest, s.pkg.Files)
	if err != nil || verifySourceTree(ctx, stage, s.grant.descriptor(), s.grant.Digest, s.pkg) != nil || stage.Close() != nil {
		return "", errSourceGrant
	}
	state := "created"
	err = guard(func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if exists, e := packagecheckout.ExistingDirectory(parent, name); e != nil {
			return errDirectoryDenied
		} else if exists {
			state = "existing"
			return nil
		}
		if err := parent.Rename(tmp, name); err != nil {
			return errDirectoryDenied
		}
		tmp = ""
		return nil
	})
	if err != nil {
		return "", err
	}
	return reply(state, total)
}
