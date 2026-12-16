package admin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
)

func TestProjectDirectoryGroupSharedWriteRequiresOwner(t *testing.T) {
	_, pair := managedAccountPair(t)
	p := pair[0]
	installProjectPluginTestRuntime(t, p)
	root := filepath.Join(p.executionContext().Public, "projects")
	file := filepath.Join(root, "owner.txt")
	accountTool(t, p, "server_write", map[string]any{"path": file, "content": "original"})
	owner, err := p.scopedHostConfig(json.RawMessage(`{}`))
	if err != nil || !slices.Contains(owner.Roots, root) || slices.Contains(owner.Isolation.ReadOnly, root) {
		t.Errorf("owner project mount inconsistent: %v", err)
	}
	trace := p.trace
	trace.Sender, trace.TraceID = "ordinary-member", "member-scope"
	p.SetTrace(trace)
	if p.privileged() || !p.workspaceExecutionAllowed() {
		t.Fatal("invalid member fixture")
	}
	cfg, err := p.scopedHostConfig(json.RawMessage(`{}`))
	if err != nil || slices.Contains(cfg.Roots, root) || !slices.Contains(cfg.Isolation.ReadOnly, root) {
		t.Errorf("member project mount inconsistent: %v", err)
	}
	read := accountTool(t, p, "server_read", map[string]any{"path": file})
	if !strings.Contains(read, "original") {
		t.Fatal("member cannot read public project")
	}
	var info struct {
		Digest string `json:"sha256"`
	}
	if json.Unmarshal([]byte(read), &info) != nil || info.Digest == "" {
		t.Fatal("no digest")
	}
	for name, args := range map[string]any{
		"server_write":   map[string]any{"path": filepath.Join(root, "new.txt"), "content": "blocked"},
		"server_edit":    map[string]any{"path": file, "expected_sha256": info.Digest, "old_text": "original", "new_text": "changed"},
		"project_create": map[string]any{"name": "member-shared", "shared": true},
	} {
		raw, _ := json.Marshal(args)
		if _, err := p.Call(t.Context(), name, raw); err == nil {
			t.Errorf("member admitted to %s on public projects", name)
		}
	}
	for _, path := range []string{filepath.Join(root, "new.txt"), filepath.Join(root, "member-shared"), filepath.Join(p.executionContext().Public, "manifests", "member-shared.json")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected public change: %s", filepath.Base(path))
		}
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "original" {
		t.Errorf("member changed public file: %v", err)
	}
	accountTool(t, p, "project_create", map[string]any{"name": "private-project"})
	accountTool(t, p, "server_write", map[string]any{"path": filepath.Join(p.executionContext().Conversation, "projects", "private-project", "test.txt"), "content": "allowed"})
}

type projectDirectoryResult struct {
	agenthost.DirectoryPage
	Roots     []string `json:"roots"`
	ReadOnly  []string `json:"read_only_roots"`
	Mode      string   `json:"mode"`
	Execution string   `json:"execution_tool"`
}

func readProjectDirectories(t *testing.T, p *permittedTools, args map[string]any) projectDirectoryResult {
	t.Helper()
	value := accountTool(t, p, "server_status", args)
	var page projectDirectoryResult
	if err := json.Unmarshal([]byte(value), &page); err != nil || len(page.Version) != 64 || page.Total == 0 || len(page.Directories) != len(page.Roots)+len(page.ReadOnly) {
		t.Fatal("invalid directory page", value, err)
	}
	return page
}

func (page projectDirectoryResult) expect(t *testing.T, kind, path string, ops ...string) {
	t.Helper()
	for _, dir := range page.Directories {
		if dir.Path == path {
			if dir.Source != kind || dir.ID == "" || !slices.Equal(dir.Operations, ops) {
				t.Fatalf("wrong grant: %+v, want %s %v", dir, kind, ops)
			}
			return
		}
	}
	t.Fatalf("missing %s mount: %+v", kind, page)
}

func TestProjectDirectoryPageScopes(t *testing.T) {
	f, accounts := managedAccountPair(t)
	p := accounts[0]
	installProjectPluginTestRuntime(t, p)
	x := p.executionContext()
	external := filepath.Join(t.TempDir(), "合成 只读项目")
	if err := os.Mkdir(external, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(external, "note.txt")
	if err := os.WriteFile(file, []byte("synthetic text"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := p.manager.agent.config()
	cfg.ExternalReadOnly = []string{external, x.Private, accounts[1].executionContext().Private, p.manager.dir}
	if err := p.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(x.Public, "projects")
	owner := readProjectDirectories(t, p, map[string]any{"limit": 1})
	if owner.Offset != 0 || owner.Next == "" || len(owner.Directories) != 1 || owner.Limit != 1 || owner.Total < 6 {
		t.Fatal(owner)
	}
	if owner.Mode != "files" || owner.Execution != "" {
		t.Fatal("unconfigured runner", owner)
	}
	owner.expect(t, "wechat_conversation", x.Conversation, "list", "read", "search", "write", "edit")
	rest := readProjectDirectories(t, p, map[string]any{"limit": 999999999, "cursor": owner.Next})
	if rest.Offset != 1 || rest.Limit != 999999999 || len(rest.Directories) != rest.Total-1 || rest.Next != "" || rest.Version != owner.Version {
		t.Fatal(rest)
	}
	rest.expect(t, "public_projects", shared, "list", "read", "search", "write", "edit")
	rest.expect(t, "public_models", filepath.Join(x.Public, "models"), "list", "read", "search")
	rest.expect(t, "external_project", external, "list", "read", "search")
	for _, path := range cfg.ExternalReadOnly[1:] {
		if slices.Contains(rest.ReadOnly, path) || slices.Contains(rest.Roots, path) {
			t.Fatal("private parent exposed", path)
		}
	}
	deniedAccountTool(t, p, "server_status", map[string]any{"cursor": owner.Next, "global": true})
	deniedAccountTool(t, p, "server_status", map[string]any{"limit": 0})
	deniedAccountTool(t, p, "server_status", map[string]any{"path": external})
	global := readProjectDirectories(t, p, map[string]any{"global": true})
	global.expect(t, "wechat_account", x.Private, "list", "read", "search", "write", "edit")
	trace := p.trace
	trace.Sender = "member"
	p.SetTrace(trace)
	deniedAccountTool(t, p, "server_status", map[string]any{"cursor": owner.Next})
	deniedAccountTool(t, p, "server_status", map[string]any{"global": true})
	member := readProjectDirectories(t, p, map[string]any{})
	member.expect(t, "public_projects", shared, "list", "read", "search")
	member.expect(t, "external_project", external, "list", "read", "search")
	if strings.Contains(accountTool(t, p, "project_list", map[string]any{}), `"private_workspace":"`+strings.ReplaceAll(x.Private, `\`, `\\`)+`"`) {
		t.Fatal("private mount advertised in public catalog")
	}
	if result := accountTool(t, p, "server_search", map[string]any{"path": external, "content": "synthetic"}); !strings.Contains(result, "note.txt") {
		t.Fatal(result)
	}
	deniedAccountTool(t, p, "server_write", map[string]any{"path": filepath.Join(external, "denied.txt"), "content": "no"})
	trace.Thread = "other@chatroom"
	p.SetTrace(trace)
	other := readProjectDirectories(t, p, map[string]any{"limit": 1})
	if other.Directories[0].Path == x.Conversation || other.Version == member.Version {
		t.Fatal("thread isolation")
	}
	deniedAccountTool(t, p, "server_list", map[string]any{"path": x.Conversation})
	cfg = p.manager.agent.config()
	cfg.Host.Mode = "read"
	if err := p.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	deniedAccountTool(t, p, "server_status", map[string]any{"cursor": other.Next})
	ro := readProjectDirectories(t, p, map[string]any{})
	if ro.Mode != "read" || ro.Execution != "" {
		t.Fatal(ro)
	}
	for _, dir := range ro.Directories {
		if !slices.Equal(dir.Operations, []string{"list", "read", "search"}) {
			t.Fatal(dir)
		}
	}
	deniedAccountTool(t, p, "server_write", map[string]any{"path": filepath.Join(other.Directories[0].Path, "forbidden.txt"), "content": "no"})
	cfg = p.manager.agent.config()
	cfg.ExternalReadOnly = nil
	if err := p.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(readProjectDirectories(t, p, map[string]any{}).ReadOnly, external) {
		t.Fatal("withdrawn project visible")
	}
	deniedAccountTool(t, p, "server_read", map[string]any{"path": file})
	fishManage(t, f, "test", "bind_fish", 200)
	p.SetTrace(companion.Input{Channel: "wechat", Account: p.manager.native.Account(), Thread: "wxid_owner", Sender: "wxid_owner", TraceID: "home-check", Mode: "direct"})
	fish := readProjectDirectories(t, p, map[string]any{"fish_home": true})
	if len(fish.Roots) != 1 || fish.Directories[0].Source != "fish_home" || fish.Roots[0] == x.Private || !slices.Contains(fish.ReadOnly, shared) {
		t.Fatal(fish)
	}
}
