package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
)

func directoryStatus(t *testing.T, tools *localToolSet, args any) agenthost.DirectoryPage {
	t.Helper()
	raw := localWorkspaceToolCall(t, tools, "server_status", args)
	var page agenthost.DirectoryPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Version) != 64 || page.Total < 1 || len(page.Directories) < 1 {
		t.Fatal("invalid page", err, raw)
	}
	return page
}

func denyDirectoryCall(t *testing.T, tools *localToolSet, name string, args any) {
	t.Helper()
	raw, _ := json.Marshal(args)
	if result, err := tools.Call(t.Context(), name, raw); err == nil || result != "" {
		t.Fatal(name, "unexpected result", result, err)
	}
}

func TestLocalDirectoryPaginationAndReadOnly(t *testing.T) {
	f := localChatFixture(t)
	tools := noticeToolSet(t, f, "dir-page", true)
	first := directoryStatus(t, tools, map[string]any{"limit": 1})
	root := first.Directories[0]
	if root.ID != "home" || root.Source != "agent_home" || first.Offset != 0 || first.Next == "" || first.Limit != 1 || len(first.Directories) != 1 || !slices.Contains(root.Operations, "write") || slices.Contains(root.Operations, "execute") {
		t.Fatal(first)
	}
	next := directoryStatus(t, tools, map[string]any{"cursor": first.Next, "limit": 999999999})
	if next.Version != first.Version || next.Offset != 1 || next.Next != "" || len(next.Directories) != first.Total-1 || next.Limit != 999999999 {
		t.Fatal(next)
	}
	found := false
	for _, dir := range next.Directories {
		if dir.Parent != "home" || filepath.Dir(dir.Path) != root.Path {
			t.Fatal(dir)
		}
		if dir.Source == "personal_tools" {
			found = true
		}
	}
	if !found {
		t.Fatal("personal tools missing")
	}
	for _, bad := range []any{map[string]any{"limit": 0}, map[string]any{"cursor": first.Next + "x"}, map[string]any{"path": root.Path}, map[string]any{"global": true}} {
		denyDirectoryCall(t, tools, "server_status", bad)
	}
	localWorkspaceToolCall(t, tools, "server_write", map[string]any{"path": "works/测试.txt", "content": "file contents"})
	tools.inspectOnly = true
	read := directoryStatus(t, tools, map[string]any{})
	if read.Version == first.Version || !slices.Equal(read.Directories[0].Operations, []string{"list", "read", "search"}) {
		t.Fatal(read)
	}
	denyDirectoryCall(t, tools, "server_status", map[string]any{"cursor": first.Next})
	denyDirectoryCall(t, tools, "server_write", map[string]any{"path": "works/another.txt", "content": "denied"})
	if out := localWorkspaceToolCall(t, tools, "server_read", map[string]any{"path": "works/测试.txt"}); !strings.Contains(out, "file contents") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(root.Path, "works", "another.txt")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestLocalDirectoryRevocationAndRestart(t *testing.T) {
	f := localChatFixture(t)
	tools := noticeToolSet(t, f, "dir-old", true)
	unused := noticeToolSet(t, f, "dir-unused", true)
	first := directoryStatus(t, tools, map[string]any{"limit": 1})
	store := f.handler.chat.grants
	saved := store.View()
	saved.Files = false
	saved, err := store.Save(saved)
	if err != nil {
		t.Fatal(err)
	}
	if tools.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("old result accepted")
	}
	for _, subject := range []*localToolSet{tools, unused, noticeToolSet(t, f, "dir-closed", true)} {
		denyDirectoryCall(t, subject, "server_status", map[string]any{})
		denyDirectoryCall(t, subject, "server_write", map[string]any{"path": "blocked.txt", "content": "denied"})
		denyDirectoryCall(t, subject, localProcessTool, map[string]any{"action": "start"})
		if strings.Contains(subject.AgentContext(t.Context()), `"home":`) {
			t.Fatal("home leaked")
		}
		all, _ := subject.List(t.Context())
		if hasTool(all, "server_status") || hasTool(all, "server_read") {
			t.Fatal("file tools leaked")
		}
	}
	saved.Files = true
	saved.Process = false
	if _, err := store.Save(saved); err != nil {
		t.Fatal(err)
	}
	denyDirectoryCall(t, unused, "server_status", map[string]any{})
	f = localRestartChat(t, f)
	fresh := noticeToolSet(t, f, "dir-fresh", true)
	denyDirectoryCall(t, fresh, "server_status", map[string]any{"cursor": first.Next})
	denyDirectoryCall(t, fresh, localProcessTool, map[string]any{"action": "list"})
	next := directoryStatus(t, fresh, map[string]any{})
	if next.Version == first.Version || next.Directories[0].Path != first.Directories[0].Path {
		t.Fatal(next)
	}
	paused, err := f.handler.home.identity.SetHomeAccess(fresh.homeRevision, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.handler.home.identity.SetHomeAccess(paused.LocalOwner.Revision, true); err != nil {
		t.Fatal(err)
	}
	denyDirectoryCall(t, fresh, "server_status", map[string]any{})
	if _, err = os.Stat(filepath.Join(first.Directories[0].Path, "blocked.txt")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func creatorDirectoryTools(t *testing.T, f *localHomeFixture, app, trace string) *localToolSet {
	store, in, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	in.Thread = companion.LocalCreatorThread(in.Sender, app)
	in.TraceID, in.Text = trace, "合成文件测试"
	in.OriginalText = &in.Text
	in.Source = &companion.SourceRef{MessageID: in.TraceID}
	in.MessageTime = time.Now().UTC().Format(time.RFC3339Nano)
	if err = store.Observe(in, localConversationConfig(""), time.Now()); err != nil {
		t.Fatal(err)
	}
	tools := f.handler.chat.tools(store, in)
	tools.run, err = store.OpenLocalToolRun(t.Context(), in, true)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func TestLocalDirectoryCreatorBoundaries(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	main := noticeToolSet(t, f, "main-file", true)
	home := directoryStatus(t, main, map[string]any{"limit": 1})
	bili, dy := creatorDirectoryTools(t, f, "bilibili", "files-bilibili"), creatorDirectoryTools(t, f, "douyin", "files-douyin")
	a := directoryStatus(t, bili, map[string]any{"limit": 1})
	b := directoryStatus(t, dy, map[string]any{})
	if a.Version == b.Version || a.Directories[0].Path == b.Directories[0].Path || a.Directories[0].Source != "application_workspace" || a.Directories[0].Path != filepath.Join(home.Directories[0].Path, "Workbenches", "bilibili") {
		t.Fatal(a, b)
	}
	denyDirectoryCall(t, dy, "server_status", map[string]any{"cursor": a.Next})
	denyDirectoryCall(t, bili, "server_status", map[string]any{"cursor": home.Next})
	for _, tools := range []*localToolSet{bili, dy} {
		all, err := tools.List(t.Context())
		if err != nil || !hasTool(all, "server_status") || hasTool(all, localProcessTool) {
			t.Fatal(err)
		}
		denyDirectoryCall(t, tools, localProcessTool, map[string]any{"action": "list"})
		localWorkspaceToolCall(t, tools, "server_write", map[string]any{"path": "works/test.txt", "content": tools.creatorApp})
		if out := localWorkspaceToolCall(t, tools, "server_read", map[string]any{"path": "works/test.txt"}); !strings.Contains(out, `"content":"`+tools.creatorApp+`"`) {
			t.Fatal(out)
		}
	}
	denyDirectoryCall(t, bili, "server_read", map[string]any{"path": filepath.Join(b.Directories[0].Path, "works", "test.txt")})
	denyDirectoryCall(t, dy, "server_list", map[string]any{"path": home.Directories[0].Path})
	main.publicUseOnly = true
	denyDirectoryCall(t, main, "server_status", map[string]any{})
}

func TestLocalDirectoryDamagedGrantsStayClosed(t *testing.T) {
	f := localChatFixture(t)
	tools := noticeToolSet(t, f, "dir-damaged", true)
	store := f.handler.chat.grants
	if _, err := store.Save(store.View()); err != nil {
		t.Fatal(err)
	}
	damaged := "{"
	if err := os.WriteFile(store.path, []byte(damaged), 0600); err != nil {
		t.Fatal(err)
	}
	denyDirectoryCall(t, tools, "server_status", map[string]any{})
	fresh := noticeToolSet(t, f, "dir-damaged-fresh", true)
	denyDirectoryCall(t, fresh, "server_status", map[string]any{})
	if _, err := store.Save(defaultLocalToolGrants()); err == nil {
		t.Fatal("overwrote damaged grants")
	}
	if data, err := os.ReadFile(store.path); err != nil || string(data) != damaged {
		t.Fatal("damaged file changed", err)
	}
}
