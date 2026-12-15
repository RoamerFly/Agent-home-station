// Package projectplugin verifies the installed project-development package
// and filters its catalog by advertised capabilities. Each caller must still
// intersect the result with user permissions and host operations.
package projectplugin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/strictjson"
)

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

const ID = "project-development"

func Capability(permission string) string {
	return map[string]string{"workspace.read": "project.workspace_read", "workspace.write": "project.workspace_write", "process.execute": "project.workspace_execute"}[permission]
}

// WorkspaceMethod binds each host operation to its own permission. Hosts
// advertise this only on project calls. Older peers use the single legacy RPC.
func WorkspaceMethod(capability string) string {
	switch capability {
	case "project.workspace_read":
		return "station/workspace/read"
	case "project.workspace_write":
		return "station/workspace/write"
	case "project.workspace_execute":
		return "station/workspace/execute"
	}
	return ""
}
func AllowsMethod(permission, method string) bool {
	expected := WorkspaceMethod(Capability(permission))
	return expected != "" && (method == expected || method == "wechat/workspace_request")
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"input_schema"`
	Permission  string          `json:"permission"`
	Operation   string          `json:"operation"`
}

func Catalog(ctx context.Context, s *pluginhost.Store) ([]Tool, pluginhost.InstalledPackage, error) {
	installed, err := s.Installed(ctx, ID)
	if err != nil || !installed.Enabled || installed.Removed || s.CheckConfiguration(ctx, ID) != nil {
		return nil, installed, errors.New("project_plugin_required")
	}
	dir, err := s.PackageDirectory(installed.Digest)
	if err != nil {
		return nil, installed, err
	}
	if _, err = pluginhost.Verify(dir); err != nil {
		return nil, installed, err
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil || digest(manifest) != installed.Digest {
		return nil, installed, errors.New("project_plugin_integrity_changed")
	}
	data, err := os.ReadFile(filepath.Join(dir, "runtime", "catalog.json"))
	if err != nil || digest(data) != installed.Package.Files["runtime/catalog.json"] {
		return nil, installed, errors.New("project_plugin_catalog_changed")
	}
	var catalog struct {
		Version int    `json:"version"`
		Tools   []Tool `json:"tools"`
	}
	if _, err := strictjson.Decode(data); err != nil || strictjson.DecodeKnownFields(data, &catalog) != nil || catalog.Version != 1 {
		return nil, installed, errors.New("project_plugin_catalog_invalid")
	}
	caps, err := s.Capabilities(ctx, ID)
	if err != nil {
		return nil, installed, err
	}
	available := map[string]bool{}
	for _, cap := range caps {
		if cap.Implementation != "ready" || !cap.Discoverable || cap.Async {
			continue
		}
		for _, permission := range []string{"workspace.read", "workspace.write", "process.execute"} {
			if cap.ID == Capability(permission) && slices.Equal(cap.Permissions, []string{permission}) {
				available[permission] = true
			}
		}
	}
	rows := []Tool{}
	for _, row := range catalog.Tools {
		if available[row.Permission] {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil, installed, errors.New("project_plugin_required")
	}
	return rows, installed, nil
}
