package admin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/comfybridge/comfytest"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/workbench/projectbridge"
)

func TestDesktopComfy(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	dir := t.TempDir()
	native := &desktopProjectNative{login: "synthetic-login"}
	cfg := defaults()
	cfg.PrivateEnabled = true
	cfg.Companion.Enabled = true
	cfg.AI = &DesktopAI{Source: "independent"}
	cfg.DirectIDs = []string{"owner", "other"}
	a := agentDefaults()
	a.Host.Mode = "files"
	a.PrivilegedThreads = []string{"*"}
	a.OwnerIDs = []string{"owner", "other"}
	m := &Manager{native: native, dir: dir, bridge: projectTestBridge{windowsBridge{dir}}, config: cfg, agent: &agentControl{settings: a}, execution: &wechatExecution{ctx: ctx, cancel: cancel, client: native, scope: native.login}}
	p := m.bridge.projects(m).(*desktopProjects)
	m.projects = p
	pol := p.policy(native.login)
	q := desktopApproval{Action: "comfy-grant", Pin: pol.Pin, Thread: "untrusted"}
	if _, e := p.action(ctx, q); e == nil {
		t.Fatal("untrusted approval")
	}
	if _, e := p.session().Call(ctx, privateComfyTool, []byte(`{"action":"list"}`)); e == nil {
		t.Fatal("missing approval")
	}
	root := os.Getenv("AHS_COMFY_PREVIEW_ROOT")
	if root == "" {
		t.Skip("requires ComfyUI CLI and project-development previews")
	}
	p.tools = filepath.Join(root, "publictools")
	backend := comfytest.Start(t)
	for _, source := range []string{"independent", "station"} {
		m.config.Enabled = false
		m.config.AI = &DesktopAI{Source: source}
		if source == "station" {
			m.config.AI.Grant = "test-grant"
		}
		req := func(q desktopApproval) any {
			t.Helper()
			r, e := p.action(ctx, q)
			if e != nil {
				t.Fatal(q.Action, e)
			}
			return r
		}
		status := req(desktopApproval{Action: "comfy-status"}).(map[string]any)
		q = desktopApproval{Action: "comfy-inspect", Thread: "owner", Port: backend.Port, Directory: backend.Directory, Pin: status["pin"].(string)}
		view := req(q).(map[string]any)
		q.Action, q.Stamp, q.Selected = "comfy-grant", view["stamp"].(string), []string{"sample"}
		req(q)
		q.Thread = "other"
		req(q)
		grants, e := p.comfyGrants()
		if e != nil {
			t.Fatal(e)
		}
		project := t.TempDir()
		if source == "station" {
			info := req(desktopApproval{Action: "status"}).(map[string]any)
			req(desktopApproval{Action: "grant", Thread: "owner", Directory: project, Ops: []string{"create"}, Program: info["approval"].(projectbridge.Program), Pin: q.Pin})
		}
		m.config.Enabled = true
		in := companion.Input{Channel: "wechat", Account: "test", Thread: "owner", Sender: "owner", TraceID: "trace", MessageTime: time.Now().Add(time.Second).Format(time.RFC3339Nano)}
		for _, change := range []func(*companion.Input){
			func(v *companion.Input) { v.IsGroup = true },
			func(v *companion.Input) { v.TaskID = "old" },
			func(v *companion.Input) { v.HistoricalReview = true },
			func(v *companion.Input) { v.MessageTime = time.Now().Add(-time.Hour).Format(time.RFC3339Nano) },
			func(v *companion.Input) { v.PrivateQuote = "quote" },
		} {
			bad := in
			change(&bad)
			s := p.session()
			s.SetTrace(bad)
			if _, e := s.Call(ctx, privateComfyTool, []byte(`{"action":"list"}`)); e == nil {
				t.Fatal("unexpected generation access")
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
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, tool := range tools {
			if tool.Name == privateComfyTool {
				found = true
				if strings.Contains(string(tool.InputSchema), `"export"`) != (source == "station") {
					t.Fatal("export rights")
				}
			}
		}
		if !found || !desktopEphemeral(privateComfyTool) {
			t.Fatal("missing private tool")
		}
		call := func(args string) string {
			t.Helper()
			out, e := caller.Call(ctx, privateComfyTool, []byte(args))
			if e != nil {
				t.Fatal(args, e)
			}
			return out
		}
		if out := call(`{"action":"jobs"}`); out != "[]" {
			t.Fatal("jobs crossed source", out)
		}
		if out := call(`{"action":"list"}`); !strings.Contains(out, "width") || strings.Contains(out, "registry.json") {
			t.Fatal(out)
		}
		var job comfybridge.Job
		out := call(`{"action":"run","workflow":"sample","inputs":{"width":96}}`)
		if json.Unmarshal([]byte(out), &job) != nil || job.ID == "" || job.State != "submitted" || strings.Contains(out, "ticket") {
			t.Fatal(out)
		}
		other := p.session()
		in.Thread, in.Sender = "other", "other"
		other.SetTrace(in)
		args := `{"action":"status","task_id":"` + job.ID + `"}`
		if _, e = other.Call(ctx, privateComfyTool, []byte(args)); e == nil {
			t.Fatal("cross-contact lookup")
		}
		if out := call(args); !strings.Contains(out, "completed") {
			t.Fatal(out)
		}
		if jobs := req(desktopApproval{Action: "comfy-jobs", Pin: q.Pin, Thread: "owner", Previous: grants["owner"].ID}).([]comfybridge.Job); len(jobs) != 1 || jobs[0].State != "completed" {
			t.Fatal(jobs)
		}
		export := `{"action":"export","task_id":"` + job.ID + `","path":"result.png"}`
		if source == "station" {
			call(export)
			if stat, e := os.Stat(filepath.Join(project, "result.png")); e != nil || stat.Size() == 0 {
				t.Fatal(e)
			}
		} else if _, e = caller.Call(ctx, privateComfyTool, []byte(export)); e == nil {
			t.Fatal("unapproved export")
		}
		if out := call(`{"action":"cancel","task_id":"` + job.ID + `"}`); !strings.Contains(out, `"cancel_dispatched":false`) {
			t.Fatal(out)
		}
		m.config.AI.Revision = "changed"
		if s.ValidateGenerationSources(ctx) == nil {
			t.Fatal("source changed")
		}
		m.config.AI.Revision = ""
		for thread, g := range grants {
			req(desktopApproval{Action: "comfy-revoke", Thread: thread, Previous: g.ID})
		}
		if s.ValidateGenerationSources(ctx) == nil {
			t.Fatal("revoked access")
		}
	}
	if backend.Posts.Load() != 2 || backend.Cancels.Load() != 2 {
		t.Fatal("unexpected backend calls")
	}
}
