package admin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/externalbridge/externaltest"
)

func TestDesktopExternal(t *testing.T) {
	base := os.Getenv("AHS_EXTERNAL_ROOT")
	if base == "" {
		t.Skip("requires external-tools")
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	dir := t.TempDir()
	native := &desktopProjectNative{login: "synthetic-login"}
	cfg := defaults()
	cfg.PrivateEnabled = true
	cfg.Companion.Enabled = true
	cfg.AI = &DesktopAI{Source: "independent"}
	cfg.DirectIDs = []string{"owner", "other"}
	a := agentDefaults()
	a.Host.Mode = "off"
	a.PrivilegedThreads = []string{"*"}
	a.OwnerIDs = []string{"owner", "other"}
	m := &Manager{native: native, dir: dir, bridge: projectTestBridge{windowsBridge{dir}}, config: cfg, agent: &agentControl{settings: a}, execution: &wechatExecution{ctx: ctx, cancel: cancel, client: native, scope: native.login}}
	p := m.bridge.projects(m).(*desktopProjects)
	m.projects = p

	p.tools = filepath.Join(base, "publictools")
	service := externaltest.Start(t)
	for _, source := range []string{"independent", "station"} {
		m.config.Enabled = false
		m.config.AI = &DesktopAI{Source: source}
		if source == "station" {
			m.config.AI.Grant = "test-grant"
		}
		req := func(q desktopApproval) any {
			t.Helper()
			v, e := p.action(ctx, q)
			if e != nil {
				t.Fatal(q.Action, e)
			}
			return v
		}
		status := req(desktopApproval{Action: "external-status"}).(map[string]any)
		q := desktopApproval{Action: "external-inspect", Thread: "owner", Pin: status["pin"].(string), Directory: service.File}
		q.Stamp = req(q).(map[string]any)["stamp"].(string)
		q.Action, q.Selected = "external-grant", []string{"call:demo__echo"}
		req(q)
		m.config.Enabled = true
		in := companion.Input{Channel: "wechat", Account: "test", Thread: "owner", Sender: "owner", TraceID: "trace", MessageTime: time.Now().Add(time.Second).Format(time.RFC3339Nano)}
		for _, mutate := range []func(*companion.Input){
			func(x *companion.Input) { x.Sender = "other"; x.Thread = "other" },
			func(x *companion.Input) { x.IsGroup = true },
			func(x *companion.Input) { x.PrivateQuote = "quote" },
			func(x *companion.Input) { x.MessageTime = time.Now().Add(-time.Hour).Format(time.RFC3339Nano) },
		} {
			bad := in
			mutate(&bad)
			s := p.session()
			s.SetTrace(bad)
			if tools, _ := s.List(ctx); len(tools) != 0 {
				t.Fatal("unapproved trace")
			}
		}
		local := &permittedTools{manager: m}
		local.SetTrace(in)
		var s desktopProjectAccess = local.project
		var caller companion.ToolAccess = local
		if source == "station" {
			linked := m.stationConversationTools(nil, *m.config.AI)
			linked.SetTrace(in)
			s, caller = linked, linked
		}
		rows, e := s.List(ctx)
		if e != nil || len(rows) != 1 || rows[0].Name != privateExternalTool || !desktopEphemeral(privateExternalTool) {
			t.Fatal(source, e, len(rows))
		}
		out, e := caller.Call(ctx, privateExternalTool, []byte(`{"action":"call","id":"call:demo__echo","arguments":{"text":"你好"}}`))
		if e != nil || !strings.Contains(out, "echo-checked") {
			t.Fatal(source, e, out)
		}
		m.config.AI.Revision = "changed"
		if s.ValidateGenerationSources(ctx) == nil {
			t.Fatal("stale source")
		}
		m.config.AI.Revision = ""
		grants, e := p.externalGrants()
		if e != nil {
			t.Fatal(e)
		}
		req(desktopApproval{Action: "external-revoke", Thread: "owner", Previous: grants["owner"].ID})
		if s.ValidateGenerationSources(ctx) == nil {
			t.Fatal("stale grant")
		}
	}
}
