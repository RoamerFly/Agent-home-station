package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/workbenchlink"
)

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
