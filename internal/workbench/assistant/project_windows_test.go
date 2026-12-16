package assistant

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/workbenchlink"
)

func TestProjectReapproval(t *testing.T) {
	tools := os.Getenv("AHS_TEST_PROJECT_TOOLS")
	if tools == "" {
		t.Skip("requires the project development package")
	}
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			ctx := t.Context()
			s := &reviewer{New(t.TempDir(), app), chatFixture{}, ctx}
			s.ProjectTools = tools
			cfg, e := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Model: "fixture", Base: "http://127.0.0.1:12345/v1", Thinking: "off"}}, false)
			if e != nil {
				t.Fatal(e)
			}
			q := chatRequest{Action: "history", Revision: cfg.Revision, Account: "101", Login: "r1"}
			page, e := s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			req := projectRequest{Action: "inspect", Account: q.Account, Login: q.Login, Revision: q.Revision, Scope: page.Scope}
			inspect := func() map[string]any {
				check := req
				check.Action = "inspect"
				info, e := s.projectAction(ctx, chatFixture{}, check)
				if e != nil {
					t.Fatal(e)
				}
				return info.(map[string]any)
			}
			req.Program = inspect()["approval"].(projectProgram)
			req.Action, req.Directory, req.Ops = "grant", t.TempDir(), []string{"list", "read"}
			grant, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			id := grant.(map[string]string)["project"]
			if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
				t.Fatal("stale window replaced authorization")
			}
			prev := inspect()
			if prev["previous"] != id || prev["reason"] != nil {
				t.Fatal("lost current grant")
			}
			if e = s.projectAccess(projectGrant{ID: id}).Change("work", "", []string{"list"}, false); e != nil {
				t.Fatal(e)
			}
			prev = inspect()
			if prev["previous"] != id || prev["reason"] == nil {
				t.Fatal("changed root not reported")
			}
			req.Replacement = prev["replacement"].(string)
			if _, e = s.projectAction(ctx, chatFixture{}, req); e != nil {
				t.Fatal(e)
			}
			if _, e = s.projectAction(ctx, chatFixture{}, projectRequest{Action: "revoke", Project: id}); e == nil {
				t.Fatal("stale revocation accepted")
			}
		})
	}
}

func TestProjectGrantIsolation(t *testing.T) {
	s := New(t.TempDir(), "bilibili")
	ctx := t.Context()
	g := projectGrant{ID: strings.Repeat("a", 64), Base: "active", Ops: []string{"list", "read", "search"}}
	a := s.projectAccess(g)
	owner := projecttask.Access{Caller: "local-owner", State: a.State}
	if e := owner.Change("work", t.TempDir(), g.Ops, false); e != nil {
		t.Fatal(e)
	}
	if e := a.Change("work", "", g.Ops, false); e != nil {
		t.Fatal(e)
	}
	v, e := s.projectVersion(ctx, g)
	if e != nil {
		t.Fatal(e)
	}
	g.Authorization = v
	if e = s.record(projectRecord, &g, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	if e = s.projectCurrent(ctx, g); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.projectSession(ctx, "another-login-or-model", g.ID); e != errProjectChanged {
		t.Fatal(e)
	}
	if g.allows("server_write") || g.allows("server_delete") || g.allows("server_execute") {
		t.Fatal("rights expanded")
	}
	for _, item := range g.tools() {
		if !json.Valid(item.InputSchema) || !workbenchlink.IsProjectTool(item.Name) {
			t.Fatal(item.Name)
		}
	}
	if _, e = s.projectAction(ctx, chatFixture{}, projectRequest{Action: "revoke", Project: g.ID}); e != nil {
		t.Fatal(e)
	}
	if e = s.projectCurrent(ctx, g); e == nil {
		t.Fatal("grant survived revoke")
	}
	if _, e = s.projectVersion(ctx, g); e == nil {
		t.Fatal("session survived revoke")
	}
}
