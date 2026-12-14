package station

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/identity"
	"wechat-bot/internal/workspacefs"
)

type comfyFileInput struct {
	Action   string `json:"action"`
	Root     string `json:"root"`
	Path     string `json:"path"`
	Offset   int64  `json:"offset"`
	Limit    int64  `json:"limit"`
	Content  string `json:"content"`
	Expected string `json:"expected_sha256"`
}

func (e localComfyInvocation) comfyFiles(ctx context.Context, raw json.RawMessage) (string, error) {
	var in comfyFileInput
	if strictLocalMemoryDecode(raw, &in) != nil || in.Offset < 0 || in.Limit < 0 {
		return "", errors.New("ComfyUI 文件参数无效")
	}
	if in.Action == "roots" {
		return localProcessJSON(e.resources())
	}
	rel := filepath.FromSlash(in.Path)
	if rel == "" {
		rel = "."
	}
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, ":\x00") {
		return "", errDirectoryDenied
	}
	if in.Action == "write" {
		if in.Root != "home" || !personalComfyPath(rel, false) || len(in.Content) > localComfyWorkflowMaxJSON || !json.Valid([]byte(in.Content)) || !utf8.ValidString(in.Content) {
			return "", errors.New("只可写入当前工作区 templates/comfyui 或 Temp 中不超过 4 MiB 的工作流图 JSON，登记请用 project_comfy_register")
		}
		err := e.tool.files.withFileGrant(ctx, e.grant, func() error { return in.write(ctx, e.grant.Directory, rel) })
		if err != nil {
			return "", err
		}
		return localProcessJSON(map[string]any{"root": in.Root, "path": in.Path, "bytes": len(in.Content), "sha256": localComfyDigest([]byte(in.Content))})
	}
	if in.Action != "list" && in.Action != "read" {
		return "", errors.New("ComfyUI 文件操作无效")
	}
	base := e.grant.Directory
	allowed := personalComfyPath
	models := false
	if in.Root != "home" {
		dep, err := e.tool.projectTools.readComfyDeployment()
		if err != nil || !dep.Configured || dep.Configuration == nil {
			return "", errDirectoryDenied
		}
		r := dep.Configuration
		switch in.Root {
		case "workflows":
			base = r.Workflows
			flows, err := loadLocalComfyWorkflows(base)
			if err != nil {
				return "", errLocalComfyWorkflowSetup
			}
			members := map[string]bool{".": true}
			for _, w := range flows {
				path, err := filepath.Rel(base, w.GraphPath())
				if err != nil || !filepath.IsLocal(path) {
					return "", errDirectoryDenied
				}
				members[path] = false
				for d := filepath.Dir(path); d != "."; d = filepath.Dir(d) {
					members[d] = true
				}
			}
			allowed = func(path string, dir bool) bool { kind, ok := members[path]; return ok && kind == dir }
		case "models", "model_library":
			models = true
			base = r.Models
			if in.Root == "model_library" {
				base = r.ModelLibrary
			}
			allowed = func(path string, dir bool) bool { return comfyModelPath(in.Root, path, dir) }
		default:
			return "", errDirectoryDenied
		}
	}
	if base == "" || !allowed(rel, in.Action == "list") {
		return "", errDirectoryDenied
	}
	root, err := workspacefs.OpenPath(base)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if in.Action == "list" {
		return in.list(ctx, root, rel, allowed)
	}
	parent, err := workspacefs.OpenExistingDirectory(root, filepath.Dir(rel))
	if err != nil {
		return "", err
	}
	defer parent.Close()
	f, err := openComfyRegular(parent, filepath.Base(rel))
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if models {
		return localProcessJSON(map[string]any{"root": in.Root, "path": in.Path, "bytes": info.Size(), "binary": true, "metadata_only": true})
	}
	if info.Size() > localComfyWorkflowMaxJSON {
		return "", errors.New("工作流超过 4 MiB 图文件上限")
	}
	data, err := io.ReadAll(io.LimitReader(f, localComfyWorkflowMaxJSON+1))
	if err != nil || len(data) > localComfyWorkflowMaxJSON || !utf8.Valid(data) {
		return "", errors.New("工作流图不是有效 UTF-8 文本或文件过大")
	}
	if in.Limit == 0 {
		in.Limit = 65536
	}
	start := min(int64(len(data)), in.Offset)
	if start < int64(len(data)) && !utf8.RuneStart(data[start]) {
		return "", errors.New("offset 需在 UTF-8 字符起点")
	}
	end := start + min(in.Limit, int64(len(data))-start)
	for end < int64(len(data)) && !utf8.RuneStart(data[end]) {
		end++
	}
	return localProcessJSON(map[string]any{"root": in.Root, "path": in.Path, "content": string(data[start:end]), "bytes": len(data), "sha256": localComfyDigest(data), "offset": start, "limit": in.Limit, "effective_limit": end - start, "next_offset": end, "has_more": end < int64(len(data))})
}

func personalComfyPath(path string, dir bool) bool {
	if dir && (path == "." || path == "Temp" || path == "templates" || path == filepath.Join("templates", "comfyui")) {
		return true
	}
	name, ok := strings.CutPrefix(filepath.ToSlash(path), "templates/comfyui/")
	if !ok {
		name, ok = strings.CutPrefix(filepath.ToSlash(path), "Temp/")
	}
	if !ok || strings.EqualFold(name, localComfyWorkflowRegistryFile) {
		return false
	}
	if dir {
		name += "/graph.json"
	}
	return localComfyGraphName(name)
}

func (in comfyFileInput) list(ctx context.Context, root *os.Root, rel string, allowed func(string, bool) bool) (string, error) {
	parent, err := workspacefs.OpenExistingDirectory(root, rel)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	f, err := workspacefs.OpenDirectory(parent, ".")
	if err != nil {
		return "", err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	if in.Limit == 0 {
		in.Limit = 100
	}
	var count int64
	rows := []map[string]any{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name := filepath.Join(rel, entry.Name())
		if entry.Type()&os.ModeSymlink != 0 || !allowed(name, entry.IsDir()) {
			continue
		}
		info, err := parent.Lstat(entry.Name())
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !allowed(name, info.IsDir()) || !info.IsDir() && !info.Mode().IsRegular() {
			continue
		}
		if count >= in.Offset && int64(len(rows)) < in.Limit {
			rows = append(rows, map[string]any{"name": entry.Name(), "directory": info.IsDir(), "bytes": info.Size()})
		}
		count++
	}
	next := min(count, in.Offset) + int64(len(rows))
	return localProcessJSON(map[string]any{"root": in.Root, "path": in.Path, "items": rows, "total": count, "offset": min(count, in.Offset), "limit": in.Limit, "next_offset": next, "has_more": next < count})
}

func (in comfyFileInput) write(ctx context.Context, base, rel string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := workspacefs.OpenPath(base)
	if err != nil {
		return err
	}
	defer root.Close()
	parent, err := workspacefs.EnsureDirectory(root, filepath.Dir(rel))
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(rel)
	old, err := openComfyRegular(parent, name)
	if err == nil {
		data, readErr := io.ReadAll(io.LimitReader(old, localComfyWorkflowMaxJSON+1))
		old.Close()
		if readErr != nil || len(data) > localComfyWorkflowMaxJSON || !strings.EqualFold(in.Expected, localComfyDigest(data)) {
			return errors.New("工作流已存在或版本变化，请先读取并传入完整 expected_sha256")
		}
	} else if !os.IsNotExist(err) || in.Expected != "" {
		return errors.New("工作流版本不匹配或路径不可用")
	}
	return writeComfyText(ctx, parent, name, []byte(in.Content))
}

func openComfyRegular(parent *os.Root, name string) (*os.File, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errDirectoryDenied
	}
	file, err := workspacefs.OpenRegular(parent, name)
	if err != nil {
		return nil, err
	}
	if actual, err := file.Stat(); err != nil || !os.SameFile(info, actual) {
		file.Close()
		return nil, errDirectoryDenied
	}
	return file, nil
}

func writeComfyText(ctx context.Context, parent *os.Root, name string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tmp := ".comfy-write-" + identity.RandomToken()
	f, err := parent.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer parent.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close(), ctx.Err()); err != nil {
		return err
	}
	return parent.Rename(tmp, name)
}
