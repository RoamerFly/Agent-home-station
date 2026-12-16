package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/workspacefs"
)

const projectReviewPluginName = "project_review_plugin"

func projectReviewPluginTool() mcptools.Tool {
	return agentTool(projectReviewPluginName, "核对当前会话的工具源码副本与安装包基线，列出已修改、缺失及指定新增文件的 SHA-256。用于整理给主人审核的依据。先实际执行测试并记录原进程结果。digest 使用 checkout 返回值。使用 offset/limit 分页，added_paths 可提供相对于副本的新增文件。", `{"type":"object","properties":{"plugin_id":{"type":"string"},"digest":{"type":"string"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1},"added_paths":{"type":"array","items":{"type":"string"},"maxItems":128}},"required":["plugin_id","digest"],"additionalProperties":false}`)
}

type pluginReviewChange struct {
	Path       string `json:"path"`
	State      string `json:"state"`
	BaseSHA256 string `json:"base_sha256,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
}

func (p *permittedTools) reviewPluginCheckout(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		PluginID      string `json:"plugin_id"`
		Digest        string `json:"digest"`
		Offset, Limit int
		Added         []string `json:"added_paths"`
	}
	if musicStrictJSON(raw, &in) != nil || in.Offset < 0 || in.Limit < 0 || len(in.Added) > 128 {
		return "", toolInputError("plugin_review_invalid_request")
	}
	if !p.privileged() || !p.projectCheckoutPluginAllowed(ctx) || !p.manager.agentTaskActive(p.trace) {
		return "", toolInputError("plugin_review_requires_owner_workspace")
	}
	directory, err := checkoutPluginDirectory(in.PluginID, in.Digest)
	if err != nil {
		return "", toolInputError("plugin_review_invalid_baseline")
	}
	store, err := p.manager.packageStore()
	if err != nil {
		return "", err
	}
	installed, err := store.Installed(ctx, in.PluginID)
	if err != nil || installed.Removed || !installed.Enabled || installed.Digest != in.Digest {
		return "", toolInputError("当前安装包已变更。保留现有副本，重新检出当前版本后比对和测试。")
	}
	conversation, err := workspacefs.OpenPath(p.executionContext().Conversation)
	if err != nil {
		return "", toolInputError("plugin_review_checkout_missing")
	}
	defer conversation.Close()
	checkout, err := workspacefs.OpenExistingDirectory(conversation, filepath.Join("tool-sources", directory))
	if err != nil {
		return "", toolInputError("plugin_review_checkout_missing")
	}
	defer checkout.Close()

	baseline := map[string]string{"plugin.json": installed.Digest}
	for path, hash := range installed.Package.Files {
		baseline[path] = hash
	}
	for _, path := range in.Added {
		if !filepath.IsLocal(path) || path != filepath.ToSlash(filepath.Clean(path)) || path == "." || strings.ContainsAny(path, "\\:\x00") {
			return "", toolInputError("plugin_review_invalid_relative_path")
		}
		if _, exists := baseline[path]; !exists {
			baseline[path] = ""
		}
	}
	paths := make([]string, 0, len(baseline))
	for path := range baseline {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	if in.Offset > len(paths) {
		return "", toolInputError("plugin_review_offset_out_of_range")
	}
	if in.Limit == 0 {
		in.Limit = 25
	}
	end := in.Offset + min(in.Limit, len(paths)-in.Offset)
	changes := []pluginReviewChange{}
	for _, path := range paths[in.Offset:end] {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		before := baseline[path]
		after, err := reviewCheckoutFile(ctx, checkout, path)
		if err == nil && before == after {
			continue
		}
		row := pluginReviewChange{Path: path, BaseSHA256: before, SHA256: after, State: "modified"}
		switch {
		case errors.Is(err, os.ErrNotExist) && before != "":
			row.State = "missing"
		case err != nil:
			row.State = "unavailable"
		case before == "":
			row.State = "added"
		}
		changes = append(changes, row)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	current, err := store.Installed(ctx, in.PluginID)
	if err != nil || current.Removed || !current.Enabled || current.Revision != installed.Revision || current.Digest != installed.Digest || !p.privileged() || !p.projectCheckoutPluginAllowed(ctx) || !p.manager.agentTaskActive(p.trace) {
		return "", toolInputError("plugin_review_authority_or_baseline_changed")
	}
	result, err := json.Marshal(map[string]any{"plugin_id": in.PluginID, "baseline_digest": in.Digest, "version": installed.Package.Version, "changes": changes,
		"offset": in.Offset, "next_offset": end, "has_more": end < len(paths), "files_examined": end - in.Offset, "total_files": len(paths), "tests_verified": false, "review_only": true})
	return string(result), err
}

func reviewCheckoutFile(ctx context.Context, root *os.Root, path string) (string, error) {
	dir, err := workspacefs.OpenExistingDirectory(root, filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer dir.Close()
	name := filepath.Base(path)
	info, err := dir.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("plugin_review_nonregular_file")
	}
	file, err := workspacefs.OpenRegular(dir, name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", errors.New("plugin_review_file_changed")
	}
	hash := sha256.New()
	buf := make([]byte, 64<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := file.Read(buf)
		total += int64(n)
		if total > info.Size() {
			return "", errors.New("plugin_review_file_changed")
		}
		_, _ = hash.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	after, err := dir.Lstat(name)
	if err != nil || !os.SameFile(info, after) || total != info.Size() || total != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return "", errors.New("plugin_review_file_changed")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
