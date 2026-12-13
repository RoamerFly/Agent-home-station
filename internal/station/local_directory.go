package station

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
)

var errDirectoryDenied = errors.New("当前会话的目录授权已变化或未开启，请重新查询授权")

// A turn never acquires a later grant, including after a pause and resume.
func (t *localToolSet) currentDirectoryCaller(ctx context.Context) bool {
	if ctx.Err() != nil || t.publicUseOnly || t.publications == nil || t.access == nil ||
		t.creatorApp != t.access.appID || !t.grants.equal(t.publications.grants.View()) {
		return false
	}
	expected := t.access.ownerID
	if t.creatorApp != "" {
		if !t.allowsApplication(t.creatorApp) {
			return false
		}
		expected = companion.LocalCreatorThread(t.access.ownerID, t.creatorApp)
	}
	if expected == "" || expected != t.threadID {
		return false
	}
	return t.run == nil || t.run.CheckSource(ctx) == nil
}

func (t *localToolSet) fileGrant(ctx context.Context) (localWorkspaceGrant, error) {
	if !t.grants.Files || !t.currentDirectoryCaller(ctx) {
		return localWorkspaceGrant{}, errDirectoryDenied
	}
	grant, err := t.access.resolve()
	if err != nil {
		return localWorkspaceGrant{}, err
	}
	if grant.Revision != t.homeRevision {
		return localWorkspaceGrant{}, errDirectoryDenied
	}
	return grant, nil
}

func (t *localToolSet) checkDirectory(ctx context.Context, grant localWorkspaceGrant) error {
	current, err := t.fileGrant(ctx)
	if err != nil {
		return err
	}
	if current != grant {
		return errDirectoryDenied
	}
	return nil
}

func (t *localToolSet) processAvailable(ctx context.Context) bool {
	return t.process != nil && t.creatorApp == "" && t.grants.Process && t.currentDirectoryCaller(ctx)
}

func (t *localToolSet) canStart(ctx context.Context, grant localWorkspaceGrant) bool {
	if t.inspectOnly || !t.processAvailable(ctx) || !t.grants.Files || grant.Directory == "" {
		return false
	}
	cfg, err := t.process.config(grant.Directory)
	if err != nil {
		return false
	}
	for _, path := range []string{cfg.Windows.Pythonw, cfg.Windows.Helper} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func (t *localWorkspaceFileTools) status(ctx context.Context, grant localWorkspaceGrant, raw json.RawMessage) (string, error) {
	var query agenthost.DirectoryQuery
	if strictLocalMemoryDecode(raw, &query) != nil {
		return "", errors.New("目录查询只接受 limit 和 cursor")
	}
	ops := []string{"list", "read", "search"}
	mode := "read"
	if t.turn == nil || !t.turn.inspectOnly {
		ops = append(ops, "write", "edit")
		mode = "files"
	}
	execution := ""
	var toolsRevision uint64
	if t.turn != nil {
		toolsRevision = t.turn.grants.Revision
		if t.turn.canStart(ctx, grant) {
			execution = localProcessTool
			ops = append(ops, "execute")
		}
	}
	source, id := "agent_home", "home"
	if grant.AppID != "" {
		source, id = "application_workspace", "workbench."+grant.AppID
	}
	dirs := []agenthost.Directory{{ID: id, Path: grant.Directory, Source: source, Operations: ops}}
	// Only these provisioned locations inherit the same grant. Do not
	// enumerate siblings or infer privileges from a package on disk.
	for _, child := range []struct{ name, kind string }{
		{"projects", "projects"}, {"Project Tools", "personal_tools"}, {"works", "works"}, {"templates", "templates"}, {"Temp", "scratch"},
	} {
		dirs = append(dirs, agenthost.Directory{ID: id + "." + child.kind, Parent: id, Path: filepath.Join(grant.Directory, child.name), Source: child.kind, Operations: ops})
	}
	if t.turn != nil {
		sources, err := t.turn.sourceDirectories(ctx, grant, id, ops)
		if err != nil {
			return "", err
		}
		dirs = append(dirs, sources...)
	}
	var resources *comfyResourceView
	scope := localCheckpointKey(localFileCheckpointGrant(grant), toolsRevision)
	if t.turn != nil {
		resources = t.turn.comfyDirectoryView(ctx, grant)
		if resources != nil {
			scope = localCheckpointKey(scope, resources)
		}
	}
	page, err := agenthost.PageDirectories(scope, dirs, query)
	if err != nil {
		return "", err
	}
	result := struct {
		agenthost.DirectoryPage
		Comfy        *comfyResourceView `json:"comfyui,omitempty"`
		OS           string             `json:"os"`
		Arch         string             `json:"architecture"`
		Mode         string             `json:"mode"`
		Roots        []string           `json:"roots"`
		Capabilities []string           `json:"capabilities"`
		Execution    string             `json:"execution_tool,omitempty"`
		Windows      bool               `json:"windows_hidden_executor"`
	}{page, resources, runtime.GOOS, runtime.GOARCH, mode, []string{grant.Directory}, ops, execution, execution != ""}
	data, err := json.Marshal(result)
	return string(data), err
}

// Keep the same lock as the settings endpoint until the identity guard and
// file mutation have finished. No model or network activity under this lock.
func (t *localWorkspaceFileTools) withFileGrant(ctx context.Context, grant localWorkspaceGrant, write func() error) error {
	if t.turn != nil {
		if err := t.turn.checkDirectory(ctx, grant); err != nil {
			return err
		}
		store := t.turn.publications.grants
		if store != nil {
			store.mu.Lock()
			defer store.mu.Unlock()
			if now, err := store.readLocked(); err != nil || !now.equal(t.turn.grants) {
				return errDirectoryDenied
			}
		}
	}
	return t.access.withCurrentWriteGrant(grant, write)
}
