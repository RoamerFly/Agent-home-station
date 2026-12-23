package admin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/publicbridge"
)

func TestDesktopPublicReaders(t *testing.T) {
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
	pol := p.policy(native.login)
	if len(pol.Owners) != 0 || len(pol.PublicOwners) != 2 {
		t.Fatal("file permissions required")
	}
	q := desktopApproval{Action: "public-grant", Thread: "owner", Pin: pol.Pin}
	p.tools = dir
	if _, e := p.action(ctx, q); e == nil {
		t.Fatal("approved empty selection")
	}
	base := os.Getenv("AHS_PUBLIC_PREVIEW_ROOT")
	if base == "" {
		t.Skip("set AHS_PUBLIC_PREVIEW_ROOT to extracted public readers")
	}
	p.tools = filepath.Join(base, "publictools")
	for _, source := range []string{"independent", "station"} {
		m.config.Enabled = false
		m.config.AI = &DesktopAI{Source: source}
		if source == "station" {
			m.config.AI.Grant = "test-grant"
		}
		status, e := p.action(ctx, desktopApproval{Action: "public-status"})
		if e != nil {
			t.Fatal(e)
		}
		view := status.(map[string]any)
		q.Pin = view["pin"].(string)
		readers := view["readers"].(publicbridge.Readers)
		q.Readers = publicbridge.Readers{Share: readers.Share}
		if _, e = p.action(ctx, q); e != nil {
			t.Fatal(e, view["warning"])
		}
		second := q
		second.Thread = "other"
		second.Readers = publicbridge.Readers{Web: readers.Web}
		if _, e = p.action(ctx, second); e != nil {
			t.Fatal(e)
		}
		m.config.Enabled = true
		in := companion.Input{Channel: "wechat", Account: "test", Thread: "owner", Sender: "owner", TraceID: "trace", MessageTime: time.Now().Add(time.Second).Format(time.RFC3339Nano)}
		for _, change := range []func(*companion.Input){
			func(v *companion.Input) { v.IsGroup = true },
			func(v *companion.Input) { v.TaskID = "task" },
			func(v *companion.Input) { v.MessageTime = time.Now().Add(-time.Hour).Format(time.RFC3339Nano) },
			func(v *companion.Input) { v.HistoricalReview = true },
		} {
			bad := in
			change(&bad)
			s := p.session()
			s.SetTrace(bad)
			if tools, _ := s.List(ctx); len(tools) != 0 {
				t.Fatal("unexpected tools", tools)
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
		tools, e := s.List(ctx)
		if e != nil || len(tools) != 1 || tools[0].Name != privateShareTool {
			t.Fatal(tools, e)
		}
		if _, e = caller.Call(ctx, privateWebTool, []byte(`{"operation":"search","query":"fixture"}`)); e == nil {
			t.Fatal("web not granted")
		}
		out, e := caller.Call(ctx, privateShareTool, []byte(`{"url":"https://channels.weixin.qq.com/test"}`))
		if e != nil || !strings.Contains(out, "wechat_channels_requires_wechat") {
			t.Fatal(source, out, e)
		}
		m.config.AI.Revision = "changed"
		if s.ValidateGenerationSources(ctx) == nil {
			t.Fatal("changed AI accepted")
		}
		m.config.AI.Revision = ""
		grants, e := p.publicGrants()
		if e != nil {
			t.Fatal(e)
		}
		revoke := func(thread string) {
			if _, e := p.action(ctx, desktopApproval{Action: "public-revoke", Thread: thread, Previous: grants[thread].ID}); e != nil {
				t.Fatal(e)
			}
		}
		revoke("owner")
		if s.ValidateGenerationSources(ctx) == nil {
			t.Fatal("revoked grant accepted")
		}
		in.Thread, in.Sender = "other", "other"
		other := p.session()
		other.SetTrace(in)
		if tools, e := other.List(ctx); e != nil || len(tools) != 1 || tools[0].Name != privateWebTool {
			t.Fatal("other grant lost", tools, e)
		}
		out, e = other.Call(ctx, privateWebTool, []byte(`{"operation":"research","research":{"mode":"page","urls":["http://127.0.0.1/"]}}`))
		if e != nil || !strings.Contains(out, "private_destination") {
			t.Fatal("research bridge", source, out, e)
		}
		revoke("other")
	}
}
