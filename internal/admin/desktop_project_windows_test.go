package admin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/workbench/projectbridge"
)

type desktopProjectNative struct {
	fakeNative
	login string
}

func (n *desktopProjectNative) ExecutionScope(context.Context) (string, error) { return n.login, nil }

type projectTestBridge struct{ windowsBridge }

func (b projectTestBridge) verify(_ context.Context, _ string, a DesktopAI) error {
	if a.Grant != "test-grant" {
		return errStationChanged
	}
	return nil
}

func TestDesktopProjectSession(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	dir := t.TempDir()
	native := &desktopProjectNative{login: "fake-login"}
	cfg := defaults()
	cfg.PrivateEnabled = true
	cfg.Companion.Enabled = true
	cfg.AI = &DesktopAI{Source: "independent"}
	cfg.DirectIDs = []string{"owner", "other"}
	a := agentDefaults()
	a.PrivilegedThreads = []string{"*"}
	a.OwnerIDs = []string{"owner"}
	m := &Manager{native: native, dir: dir, bridge: projectTestBridge{windowsBridge{dir}}, config: cfg, agent: &agentControl{settings: a}, execution: &wechatExecution{ctx: ctx, cancel: cancel, client: native, scope: native.login}}
	p := m.bridge.projects(m).(*desktopProjects)
	m.projects = p
	in := companion.Input{Channel: "wechat", Thread: "owner", Sender: "owner", TraceID: "trace", Account: "test", MessageTime: time.Now().Add(time.Second).Format(time.RFC3339Nano)}
	fake := desktopGrant{Chat: projectbridge.Chat{Rights: projectbridge.Rights{ID: "grant", Ops: []string{"read"}}}, Since: time.Now(), Thread: "owner", Pin: p.binding(p.policy(native.login).Pin)}
	// Exercise the same encrypted record and authorization checks even when
	// the optional built CLI is unavailable in a source-only checkout.
	saveProjectFixture(t, p, fake)
	m.config.Enabled = true
	session := p.session()
	session.SetTrace(in)
	if tools, err := session.List(ctx); err != nil || len(tools) != 2 {
		t.Fatal(tools, err)
	}
	for _, change := range []func(*companion.Input){
		func(v *companion.Input) { v.Thread = "other"; v.Sender = "other" },
		func(v *companion.Input) { v.Sender = "other" },
		func(v *companion.Input) { v.Account = "second" },
		func(v *companion.Input) { v.IsGroup = true },
		func(v *companion.Input) { v.TaskID = "job" },
		func(v *companion.Input) { v.MessageTime = time.Now().Add(-time.Hour).Format(time.RFC3339Nano) },
	} {
		bad := in
		change(&bad)
		s := p.session()
		s.SetTrace(bad)
		if tools, _ := s.List(ctx); len(tools) != 0 {
			t.Fatal("unexpected access", bad)
		}
	}
	m.config.AI.Revision = "changed"
	if session.ValidateGenerationSources(ctx) == nil {
		t.Fatal("old model still authorized")
	}
	m.config.AI.Revision = ""
	m.agent.settings.Revision++
	if session.ValidateGenerationSources(ctx) == nil {
		t.Fatal("old permission still authorized")
	}
	if e := os.Remove(p.file()); e != nil {
		t.Fatal(e)
	}
	p.tools = os.Getenv("AHS_TEST_PROJECT_TOOLS")
	if p.tools == "" {
		return
	}
	root := t.TempDir()
	for _, source := range []string{"independent", "station"} {
		m.config.Enabled = false
		m.config.AI = &DesktopAI{Source: source, Revision: "test-" + source}
		if source == "station" {
			m.config.AI.Grant = "test-grant"
		}
		v, e := p.action(ctx, desktopApproval{Action: "status"})
		if e != nil {
			t.Fatal(e)
		}
		view := v.(map[string]any)
		if view["warning"] != nil {
			t.Fatal(view["warning"])
		}
		q := desktopApproval{Action: "grant", Program: view["approval"].(projectbridge.Program), Directory: root, Thread: "owner", Ops: []string{"read", "create"}, Pin: view["pin"].(string)}
		if _, e = p.action(ctx, q); e != nil {
			t.Fatal(e)
		}
		m.config.Enabled = true
		input := in
		input.MessageTime = time.Now().Add(time.Second).Format(time.RFC3339Nano)
		var s desktopProjectAccess = p.session()
		if source == "independent" {
			s = &permittedTools{manager: m}
		}
		s.SetTrace(input)
		if s.MemoryResultAuthorization() == "" {
			t.Fatal("no grant")
		}
		file := source + ".txt"
		raw, e := s.Call(ctx, "desktop_project_write", []byte(`{"path":"`+file+`","content":"synthetic-text"}`))
		data, readErr := os.ReadFile(filepath.Join(root, file))
		if e != nil || readErr != nil || string(data) != "synthetic-text" {
			t.Fatal(e, readErr, raw)
		}
		raw, e = s.Call(ctx, "desktop_project_read", []byte(`{"path":"`+file+`"}`))
		if e != nil || !strings.Contains(raw, "synthetic-text") {
			t.Fatal(e, raw)
		}
		if _, e = s.Call(ctx, "desktop_project_delete", []byte("{}")); e == nil {
			t.Fatal("delete accepted")
		}
		g, e := p.load()
		if e != nil {
			t.Fatal(e)
		}
		if _, e = p.action(ctx, desktopApproval{Action: "revoke", Previous: g.ID}); e != nil {
			t.Fatal(e)
		}
		if s.ValidateGenerationSources(ctx) == nil {
			t.Fatal("stale response")
		}
		if _, e = s.Call(ctx, "desktop_project_read", []byte("{}")); e == nil {
			t.Fatal("revoked read")
		}
	}
	rows, e := p.records()
	if e != nil || len(rows) != 2 || rows[1].State != "completed" {
		t.Fatal(e, rows)
	}
}
func saveProjectFixture(t *testing.T, p *desktopProjects, g desktopGrant) {
	t.Helper()
	raw, e := json.Marshal(g)
	if e != nil {
		t.Fatal(e)
	}
	data, e := p.m.bridge.protect(p.file(), raw, true)
	if e != nil {
		t.Fatal(e)
	}
	if e = writePrivate(p.file(), data); e != nil {
		t.Fatal(e)
	}
}
