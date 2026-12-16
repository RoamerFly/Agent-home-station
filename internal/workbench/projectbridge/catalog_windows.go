package projectbridge

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

var ErrTool = errors.New("请把独立项目开发工具安装在 publictools，确认已启用且只有一个兼容版本")

type Program struct {
	Path       string `json:"program"`
	Version    string `json:"version"`
	Descriptor string `json:"descriptor"`
	SHA256     string `json:"sha256"`
}

func Discover(directory string) (Program, pluginhost.ToolCatalog, error) {
	var p Program
	if directory == "" {
		return p, pluginhost.ToolCatalog{}, ErrTool
	}
	catalog, err := pluginhost.DiscoverTools(directory)
	tool, paused := catalog.ProjectForTask()
	if err != nil || paused || tool.ID != projecttask.ID || tool.Status != "ready" || tool.Standalone == nil ||
		tool.Standalone.Protocol != tooltask.Protocol || tool.Standalone.Mode != "cli" || !pluginhost.DependencyCompatible("^0.1.0", tool.Version) ||
		!strings.EqualFold(tool.Standalone.Entrypoint, "Tool.exe") || !slices.Contains(tool.Permissions, "workspace.read") {
		return p, catalog, ErrTool
	}
	path := filepath.Join(tool.ProgramDirectory(directory), tool.Standalone.Entrypoint)
	f, err := localinput.Open(path)
	if err != nil {
		return p, catalog, ErrTool
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return p, catalog, ErrTool
	}
	return Program{Path: path, Version: tool.Version, Descriptor: tool.DescriptorSHA256, SHA256: fmt.Sprintf("%x", h.Sum(nil))}, catalog, nil
}

// SeparateDirectory excludes both a tool's tree and any parent that contains it.
func SeparateDirectory(dir, program string) bool {
	return !overlapsProject(dir, program) && plainResourcePath(dir) && plainResourcePath(program)
}

// A configuration, voice or job directory may not exist yet. Check every
// existing ancestor so a junction cannot turn separate paths into aliases.
func plainResourcePath(path string) bool {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || strings.Contains(path[2:], ":") {
		return false
	}
	for path = filepath.Clean(path); ; path = filepath.Dir(path) {
		if path == filepath.Dir(path) {
			return true
		}
		if strings.TrimRight(filepath.Base(path), " .") != filepath.Base(path) {
			return false
		}
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return false
		}
		attr, err := windows.GetFileAttributes(name)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false
		}
		if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
	}
}

func overlapsProject(a, b string) bool {
	inside := func(root, path string) bool {
		rel, e := filepath.Rel(root, path)
		return e == nil && filepath.IsLocal(rel)
	}
	return inside(a, b) || inside(b, a)
}

// A newly registered external package may overlap a previously approved
// project. Recheck before exposing tools, reading inputs or committing output.
func SeparatePackages(dir string, catalog pluginhost.ToolCatalog) bool {
	if !plainResourcePath(dir) {
		return false
	}
	for _, registered := range catalog.RegisteredDirectories() {
		if !SeparateDirectory(dir, registered) {
			return false
		}
	}
	for _, t := range catalog.Tools {
		if t.External && !SeparateDirectory(dir, t.ProgramDirectory("")) {
			return false
		}
	}
	return true
}

func (p Program) Validate(base, tools, dir string, ops []string, catalog pluginhost.ToolCatalog) error {
	if !filepath.IsAbs(dir) || len(ops) == 0 {
		return errors.New("请选择项目目录和允许的操作")
	}
	if !SeparatePackages(dir, catalog) || overlapsProject(dir, filepath.Join(base, "AgentHome")) || overlapsProject(dir, tools) ||
		overlapsProject(dir, filepath.Dir(p.Path)) || overlapsProject(dir, filepath.Join(filepath.Dir(tools), "applications")) ||
		overlapsProject(dir, filepath.Join(filepath.Dir(tools), "data")) {
		return errors.New("请选择独立的项目目录，避开程序、账号和配置目录")
	}
	tool, _ := catalog.ProjectForTask()
	supports := func(op string) bool {
		return slices.ContainsFunc(tool.Capabilities, func(c pluginhost.CatalogCapability) bool {
			return c.ID == op && c.Discoverable && c.Implementation == "ready"
		})
	}
	hasDirectory := false
	for _, right := range ops {
		if right == "recursive" {
			continue
		}
		op := Operation(right)
		if op == "" || !supports(op) ||
			IsWrite(op) && !slices.Contains(tool.Permissions, "workspace.write") {
			return errors.New("当前工具不支持所选权限，请核对版本")
		}
		if strings.HasSuffix(right, "_directory") {
			hasDirectory = true
			if !slices.Contains(ops, "list") || !slices.Contains(ops, "read") {
				return errors.New("整理目录还需允许列出目录和读取文件")
			}
			if op == "server_delete" && !supports("server_delete_preview") || op != "server_restore" && op != "server_delete" && !supports("server_copy_preview") {
				return errors.New("请更新项目开发工具以支持目录预览")
			}
		}
		if slices.Contains([]string{"edit", "delete_file", "restore_file", "copy_file", "move_file", "rename_file"}, right) && !slices.Contains(ops, "read") {
			return errors.New("编辑、整理、回收与恢复还需允许读取")
		}
	}
	if slices.Contains(ops, "recursive") && !hasDirectory {
		return errors.New("处理非空目录前请选择允许的目录操作")
	}
	return nil
}
