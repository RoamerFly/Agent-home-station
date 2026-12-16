package admin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/workspacefs"
)

// Check ancestors too. A directory below a junction is not a valid mount,
// even when the final path component looks like an ordinary directory.
func validProjectDirectory(path string) bool {
	root, err := workspacefs.OpenPath(path)
	return err == nil && root.Close() == nil
}

func (p *permittedTools) externalProjectAllowed(path string, x ExecutionContext, c agenthost.Config, privateLibraries []string) bool {
	protected := append([]string{p.manager.dir, p.manager.managedRoot(), x.Private}, privateLibraries...)
	if root := p.manager.releaseWorkspaces(); root != "" {
		protected = append(protected, filepath.Dir(root))
	}
	if p.manager.accounts != nil && p.manager.accounts.root != nil && p.manager.accounts.root.manager != nil {
		protected = append(protected, p.manager.accounts.root.manager.dir)
	}
	options, err := runtimeDeploymentOptions()
	if err != nil {
		return false
	}
	protected = append(protected, options.DocumentRuntimeRoot, options.CatalogDirectory, options.WindowsHelper, options.Python, options.Pythonw)
	protected = append(protected, options.RuntimeRoots...)
	protected = append(protected, options.DeviceToolsRoots...)
	if c.Windows != nil {
		protected = append(protected, c.Windows.Helper, c.Windows.Pythonw, c.Windows.MusicRegistration, c.Windows.Spool)
	}
	protected = append(protected, c.Roots...)
	for _, base := range protected {
		if base != "" && workspacePathsOverlap(base, path) {
			return false
		}
	}
	return validProjectDirectory(path)
}

func (p *projectPluginPolicy) directoryOperations(cfg agenthost.Config) (read, write []string, executor string) {
	allowed := map[string]bool{}
	for _, tool := range p.catalog {
		if p.p.projectPluginToolAllowed(tool, p.installed.Permissions) {
			allowed[tool.Name] = true
		}
	}
	for _, op := range []string{"list", "read", "search"} {
		if allowed["server_"+op] {
			read = append(read, op)
		}
	}
	write = slices.Clone(read)
	for _, op := range []string{"write", "edit"} {
		if allowed["server_"+op] {
			write = append(write, op)
		}
	}
	// "execute" means a process may start with this directory as its cwd.
	// Status/cancel may still be available when new tasks cannot start.
	tasks := p.p.manager.agent.config().TasksEnabled
	switch {
	case allowed["server_windows_process"] && tasks && cfg.Windows != nil:
		for _, path := range []string{cfg.Windows.Helper, cfg.Windows.Pythonw} {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				return read, write, ""
			}
		}
		executor = "server_windows_process"
	case runtime.GOOS != "windows" && allowed["server_exec"]:
		executor = "server_exec"
	case runtime.GOOS != "windows" && tasks && allowed["server_process"]:
		executor = "server_process"
	}
	if executor != "" {
		write = append(write, "execute")
	}
	return
}

func projectDirectorySource(path string, x ExecutionContext, external []string) string {
	switch path {
	case x.Conversation:
		return "wechat_conversation"
	case x.Private:
		return "wechat_account"
	case filepath.Join(x.Public, "projects"):
		return "public_projects"
	case filepath.Join(x.Public, "models"):
		return "public_models"
	case filepath.Join(x.Public, "manifests"):
		return "project_manifests"
	case filepath.Join(x.Public, "runtimes"):
		return "public_runtimes"
	}
	if filepath.Dir(path) == filepath.Join(x.Private, "tasks") {
		return "wechat_artifact_task"
	}
	if slices.Contains(external, path) {
		return "external_project"
	}
	return "runtime"
}

func (p *projectPluginPolicy) directoryStatus(ctx context.Context, cfg agenthost.Config) (any, error) {
	var in struct {
		agenthost.DirectoryQuery
		Global   bool `json:"global"`
		FishHome bool `json:"fish_home"`
	}
	if musicStrictJSON(p.request.Arguments, &in) != nil {
		return nil, errors.New("目录查询只接受 global、fish_home、limit 和 cursor")
	}
	// Keep existing node metadata. Build the path and operation fields only
	// from this invocation's effective mounts and verified package catalog.
	value, err := (agenthost.Host{Config: cfg}).Call(ctx, "server_status", p.request.Arguments)
	if err != nil {
		return nil, err
	}
	status := value.(map[string]any)
	x := p.p.executionContext()
	settings := p.p.manager.agent.config()
	read, write, executor := p.directoryOperations(cfg)
	var documents documentMounts
	if !in.Global && !in.FishHome {
		documents = p.p.documentScriptMounts(ctx, false)
	}
	dirs := []agenthost.Directory{}
	for _, path := range append(slices.Clone(cfg.Roots), cfg.Isolation.ReadOnly...) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(dirs, func(d agenthost.Directory) bool { return strings.EqualFold(d.Path, path) }) {
			continue
		}
		writable := slices.Contains(cfg.Roots, path)
		ops := read
		source := projectDirectorySource(path, x, settings.ExternalReadOnly)
		if kind := documents.source(path); kind != "" {
			source = kind
		}
		if writable {
			ops = write
			if in.FishHome {
				source = "fish_home"
			}
		}
		if len(ops) == 0 || !validProjectDirectory(path) {
			continue
		}
		id := source + "." + agentID(x.Account, x.OriginThread, source, path)
		dirs = append(dirs, agenthost.Directory{ID: id, Path: path, Source: source, Operations: ops})
	}
	scope := agentID("wechat-directories-v1", x.Account, x.OriginThread, x.Requester, strconv.FormatBool(x.Owner), strconv.Itoa(settings.Revision), p.installed.Digest, strconv.Itoa(p.installed.Revision), strconv.Itoa(p.configRevision))
	dirs, scope = p.appendSources(dirs, read, write, scope)
	page, err := agenthost.PageDirectories(scope, dirs, in.DirectoryQuery)
	if err != nil {
		return nil, err
	}
	roots, readonly := []string{}, []string{}
	for _, dir := range page.Directories {
		if slices.Contains(cfg.Roots, dir.Path) || dir.Source == "tool_checkout" {
			roots = append(roots, dir.Path)
		} else {
			readonly = append(readonly, dir.Path)
		}
	}
	status["roots"], status["read_only_roots"] = roots, readonly
	status["windows_hidden_executor"] = executor == "server_windows_process"
	status["mode"] = "read"
	if slices.Contains(write, "write") || slices.Contains(write, "edit") {
		status["mode"] = "files"
	}
	if executor != "" {
		status["mode"] = "full"
		status["execution_tool"] = executor
	}
	if runtime.GOOS == "windows" {
		delete(status, "gpu_instruction")
		delete(status, "gpu_devices_available")
		delete(status, "gpu_mounted")
	}
	status["directories"] = page.Directories
	status["authorization_version"] = page.Version
	status["offset"], status["limit"], status["total"] = page.Offset, page.Limit, page.Total
	if page.Next != "" {
		status["next_cursor"] = page.Next
	}
	return status, nil
}
