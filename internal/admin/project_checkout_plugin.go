package admin

// This is a host-owned convenience for maintaining a plugin, not a package
// installation path.  It copies a verified immutable package snapshot into
// the authorized conversation workspace; edits there can never
// change the installed package, its configuration, or its credentials.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"

	"wechat-bot/internal/packagecheckout"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workspacefs"
)

type projectCheckoutPluginInput struct {
	PluginID string `json:"plugin_id"`
	Digest   string `json:"package_digest,omitempty"`
}

// projectCheckoutPluginAllowed depends on the installed project's write grant.
// A read-only host cannot turn package inspection into a writable source tree.
func (p *permittedTools) projectCheckoutPluginAllowed(ctx context.Context) bool {
	_, _, ok := p.checkoutAdapter(ctx)
	return ok
}

func (p *permittedTools) checkoutAdapter(ctx context.Context) (*pluginhost.Store, pluginhost.InstalledPackage, bool) {
	if !p.workspaceExecutionAllowed() || ctx.Err() != nil {
		return nil, pluginhost.InstalledPackage{}, false
	}
	rows, store, installed, err := p.projectPluginCatalog(ctx)
	if err == nil {
		for _, row := range rows {
			if row.Name == "project_create" && p.projectPluginToolAllowed(row, installed.Permissions) {
				return store, installed, true
			}
		}
	}
	return nil, pluginhost.InstalledPackage{}, false
}

func checkoutPluginDirectory(id, digest string) (string, error) {
	return packagecheckout.PluginDirectory(id, digest)
}

func verifiedCheckoutSource(store *pluginhost.Store, installed pluginhost.InstalledPackage) (*os.Root, error) {
	if installed.Removed || !installed.Enabled {
		return nil, errors.New("plugin_checkout_plugin_not_enabled")
	}
	sourceDir, err := store.PackageDirectory(installed.Digest)
	if err != nil {
		return nil, err
	}
	verified, err := pluginhost.Verify(sourceDir)
	if err != nil || !reflect.DeepEqual(verified, installed.Package) {
		return nil, errors.New("plugin_checkout_source_unverified")
	}
	source, err := workspacefs.OpenPath(sourceDir)
	if err != nil {
		return nil, err
	}

	manifestFile, err := workspacefs.OpenRegular(source, "plugin.json")
	if err != nil {
		source.Close()
		return nil, errors.New("plugin_checkout_source_unverified")
	}
	manifest, readErr := io.ReadAll(io.LimitReader(manifestFile, (1<<20)+1))
	closeErr := manifestFile.Close()
	if readErr != nil || closeErr != nil || len(manifest) > 1<<20 || namedSpeechSHA(manifest) != installed.Digest {
		source.Close()
		return nil, errors.New("plugin_checkout_source_unverified")
	}
	return source, nil
}

// Pin both the actor and the project adapter which grants the copy.
func (p *permittedTools) checkoutAuthorization(ctx context.Context, raw json.RawMessage) string {
	store, project, ok := p.checkoutAdapter(ctx)
	if !ok {
		return ""
	}
	config, err := store.Configuration(ctx, projectPluginID)
	auth := p.projectPluginAuthorization(raw)
	if err != nil || auth == "" {
		return ""
	}
	return agentID(auth, project.Digest, strconv.Itoa(project.Revision), strconv.Itoa(config.Revision))
}

func (p *permittedTools) checkoutPluginSource(ctx context.Context, raw json.RawMessage) (string, error) {
	var in projectCheckoutPluginInput
	if musicStrictJSON(raw, &in) != nil || in.PluginID == "" {
		return "", toolInputError("project_checkout_invalid_request")
	}
	auth := p.checkoutAuthorization(ctx, raw)
	if auth == "" {
		return "", toolInputError("plugin_checkout_authorization_or_package_changed")
	}
	store, err := p.manager.packageStore()
	if err != nil {
		return "", err
	}
	installed, err := store.Installed(ctx, in.PluginID)
	if err != nil || installed.Removed || !installed.Enabled || installed.Package.ID != in.PluginID || in.Digest != "" && in.Digest != installed.Digest {
		return "", toolInputError("plugin_checkout_plugin_not_installed")
	}
	source, err := verifiedCheckoutSource(store, installed)
	if err != nil {
		return "", err
	}
	defer source.Close()
	valid := func() bool {
		current, err := store.Installed(ctx, in.PluginID)
		return ctx.Err() == nil && err == nil && current.Enabled && !current.Removed && current.Revision == installed.Revision && current.Digest == installed.Digest && auth == p.checkoutAuthorization(ctx, raw)
	}
	x := p.executionContext()
	conversation, err := workspacefs.EnsurePath(x.Conversation)
	if err != nil {
		return "", err
	}
	defer conversation.Close()
	root, err := workspacefs.EnsureDirectory(conversation, "tool-sources")
	if err != nil {
		return "", err
	}
	defer root.Close()
	destinationName, err := checkoutPluginDirectory(installed.Package.ID, installed.Digest)
	if err != nil {
		return "", err
	}
	destination := filepath.Join(x.Conversation, "tool-sources", destinationName)
	if exists, err := packagecheckout.ExistingDirectory(root, destinationName); err != nil {
		return "", err
	} else if exists {
		if !valid() {
			return "", toolInputError("plugin_checkout_authorization_or_package_changed")
		}
		return projectCheckoutResult(destination, installed, "existing", 0, 0)
	}
	stageName, stage, err := packagecheckout.NewStage(root)
	if err != nil {
		return "", err
	}
	defer func() {
		if stageName != "" {
			_ = root.RemoveAll(stageName)
		}
	}()
	defer stage.Close()
	total, err := packagecheckout.CopyPlugin(ctx, source, stage, installed)
	if err != nil {
		return "", err
	}
	files := len(installed.Package.Files) + 1
	// Rename is the only publish step.  If another authorized turn won the
	// race, preserve its working copy verbatim rather than repairing/clobbering
	// files that may already contain edits.
	if err = stage.Close(); err != nil {
		return "", err
	}
	if !valid() {
		return "", toolInputError("plugin_checkout_authorization_or_package_changed")
	}
	if err = root.Rename(stageName, destinationName); err != nil {
		if exists, checkErr := packagecheckout.ExistingDirectory(root, destinationName); checkErr == nil && exists && valid() {
			return projectCheckoutResult(destination, installed, "existing", 0, 0)
		}
		return "", err
	}
	stageName = ""
	return projectCheckoutResult(destination, installed, "created", files, total)
}

func projectCheckoutResult(path string, installed pluginhost.InstalledPackage, state string, files int, bytes int64) (string, error) {
	result := map[string]any{
		"state": state, "path": path, "plugin_id": installed.Package.ID,
		"version": installed.Package.Version, "digest": installed.Digest, "package_digest": installed.Digest,
		"source": "verified_installed_package", "editable": true,
		"instruction": "此目录是当前会话私有工作副本；可用 server_read/server_edit 修改并自行验证。不会修改已安装工具、配置或凭据。相同工具摘要会复用已有副本，新版本会使用新的摘要目录。",
	}
	if state == "created" {
		result["files"], result["bytes"] = files, bytes
	}
	b, err := json.Marshal(result)
	return string(b), err
}
