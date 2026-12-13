package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wechat-bot/internal/plugins"
)

func TestPluginJobScopeGroup(t *testing.T) {
	j := newJobFixture(t)
	m, p := j.f.manager, j.p
	m.config.GroupRules = append(m.config.GroupRules, GroupRule{ID: "jobs@chatroom", Mode: "mention"})
	cfg := m.agent.config()
	cfg.Host.Mode = "files"
	cfg.ExternalOwnerOnly = false
	if err := m.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	alice := p.trace
	alice.Thread = "jobs@chatroom"
	alice.IsGroup = true
	p.SetTrace(alice)
	ctx := context.Background()
	create := json.RawMessage(`{"prompt":"synthetic"}`)
	if _, err := p.Call(ctx, "demo__create", create); err != nil {
		t.Fatal(err)
	}
	task := m.agent.list(alice.Account, alice.Thread)[0]
	id := json.RawMessage(`{"task_id":"` + task.ID + `"}`)
	cancel := json.RawMessage(`{"id":"` + task.ID + `","state":"cancelled","checkpoint":"stop"}`)
	checkList := func(status string, visible bool) {
		t.Helper()
		out, err := p.callAgent(ctx, "agent_tasks", json.RawMessage(`{"status":"`+status+`"}`))
		if err != nil || strings.Contains(out, task.ID) != visible || strings.Contains(out, "remote-one") || strings.Contains(out, "legacy_configuration") {
			t.Errorf("list %s visible=%v err=%v or private data", status, visible, err)
		}
	}
	checkList("active", true)
	var pages []json.RawMessage
	for name, args := range map[string]json.RawMessage{"agent_tasks": json.RawMessage(`{"status":"active","limit":154}`), "plugin_job_status": id} {
		out, err := p.Call(ctx, name, args)
		if err != nil || name == "agent_tasks" && !strings.Contains(out, `"effective_limit":154`) {
			t.Fatal("unexpected response", err)
		}
		ref, err := p.RetainToolOutput(ctx, name, out)
		if err != nil || ref == "" {
			t.Fatal("missing page", err)
		}
		query, _ := json.Marshal(map[string]string{"result_id": ref})
		if _, err := p.readToolOutput(ctx, "tool_output_read", query); err != nil {
			t.Fatal(err)
		}
		pages = append(pages, query)
	}
	cfg = m.agent.config()
	cfg.OwnerIDs = []string{"owner"}
	cfg.PrivilegedThreads = []string{alice.Thread}
	cfg.ExternalOwnerOnly = true
	if err := m.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, query := range pages {
		if _, err := p.readToolOutput(ctx, "tool_output_read", query); err == nil {
			t.Fatal("revoked task page survived")
		}
	}
	cfg = m.agent.config()
	cfg.ExternalOwnerOnly = false
	if err := m.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	bob := alice
	bob.Sender = "bob"
	p.SetTrace(bob)
	checkList("active", false)
	if _, err := p.Call(ctx, "demo__create", create); err == nil {
		t.Error("reused someone else's claim")
	}
	for _, name := range []string{"plugin_job_status", "plugin_job_cancel"} {
		if _, err := p.Call(ctx, name, id); err == nil {
			t.Errorf("allowed peer %s", name)
		}
	}
	if _, err := p.callAgent(ctx, "agent_task", cancel); err == nil {
		t.Error("allowed generic peer cancellation")
	}
	if j.creates.Load() != 1 || j.cancels.Load() != 0 {
		t.Fatal("peer changed remote job")
	}
	p.SetTrace(alice)
	if s, err := p.Call(ctx, "plugin_job_status", id); err != nil || strings.Contains(s, "remote-one") {
		t.Fatal("unsafe summary", err)
	}
	if _, err := p.callAgent(ctx, "agent_task", cancel); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Call(ctx, "plugin_job_cancel", id); err != nil || j.cancels.Load() != 1 {
		t.Fatal("cancel replay", err)
	}
	checkList("history", true)
	p.SetTrace(bob)
	checkList("history", false)
}

func TestPluginJobScopeRevokeDuringUpload(t *testing.T) {
	j := newJobFixture(t)
	m, p := j.f.manager, j.p
	task := j.start(t)
	task.State = "running"
	task.PluginJob.Ticket.State = "completed"
	task.PluginJob.Ticket.Output = plugins.Output{Media: []plugins.MediaResult{{Kind: "file", MIMEType: "text/plain", Filename: "synthetic.txt", Base64Data: "c3ludGhldGlj"}}}
	if _, err := m.agent.saveTask(task); err != nil {
		t.Fatal(err)
	}
	m.config.Companion.Permissions.SendFile = true
	n := &fakeTools{fakeNative: j.f.native}
	called := false
	m.native = &artifactUploadHook{n, func() {
		called = true
		m.mu.Lock()
		m.mcp.Enabled = false
		m.mu.Unlock()
	}}
	trace := p.trace
	trace.TaskID = task.ID
	p.SetTrace(trace)
	out, err := p.Call(t.Context(), "plugin_job_status", json.RawMessage(`{"task_id":"`+task.ID+`"}`))
	current, _ := m.agent.lookupTask(task.ID, task.Account, task.Thread)
	if err == nil || out != "" || !called || current.PluginJob.Prepared || len(p.media) != 0 || m.uploadByID("source-one").ID != "" || n.submits.Load() != 0 {
		t.Fatal("late upload", called, err)
	}
}

func TestPluginJobScopeRejectsChangedIdentity(t *testing.T) {
	j := newJobFixture(t)
	task := j.start(t)
	m := j.f.manager
	altered := copyTask(task)
	altered.Sender = "bob"
	if _, err := m.externalJobTrace(altered); err == nil {
		t.Fatal("accepted conflicting saved sender")
	}
	if _, err := m.cancelPluginTask(t.Context(), altered); err == nil || j.cancels.Load() != 0 {
		t.Fatal("changed sender cancelled original job")
	}
	trace := j.p.trace
	trace.Sender = "bob"
	trace.TaskID = task.ID
	j.p.SetTrace(trace)
	if j.p.pluginTaskAllowed() || len(j.p.servicePluginTools()) != 0 {
		t.Fatal("borrowed another requester's continuation")
	}
}

func TestPluginJobScopeExplicitCrossConversationCancel(t *testing.T) {
	j := newJobFixture(t)
	m, p := j.f.manager, j.p
	m.config.GroupRules = append(m.config.GroupRules, GroupRule{ID: "request@chatroom", Mode: "mention"}, GroupRule{ID: "control@chatroom", Mode: "mention"})
	cfg := m.agent.config()
	cfg.Host.Mode = "files"
	cfg.OwnerIDs = []string{"alice", "bob"}
	cfg.PrivilegedThreads = []string{"request@chatroom", "control@chatroom"}
	cfg.CrossConversation = true
	if err := m.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	trace := p.trace
	trace.Thread = "request@chatroom"
	trace.IsGroup = true
	p.SetTrace(trace)
	if _, err := p.Call(t.Context(), "demo__create", json.RawMessage(`{"prompt":"synthetic"}`)); err != nil {
		t.Fatal(err)
	}
	task := m.agent.list(trace.Account, trace.Thread)[0]
	trace.Thread = "control@chatroom"
	trace.TraceID = "control"
	trace.Sender = "bob"
	p.SetTrace(trace)
	args := json.RawMessage(`{"target_task_id":"` + task.ID + `","state":"cancelled","checkpoint":"stop"}`)
	if _, err := p.Call(t.Context(), "agent_task", args); err == nil || j.cancels.Load() != 0 {
		t.Fatal("second privileged actor cancelled peer job")
	}
	trace.Sender = "alice"
	p.SetTrace(trace)
	if _, err := p.Call(t.Context(), "plugin_job_cancel", json.RawMessage(`{"task_id":"`+task.ID+`"}`)); err == nil {
		t.Fatal("implicit cross-conversation cancellation")
	}
	for range 2 {
		out, err := p.Call(t.Context(), "agent_task", args)
		if err != nil || !strings.Contains(out, "cancelled") || strings.Contains(out, "remote-one") || j.cancels.Load() != 1 {
			t.Fatal("explicit cancellation did not preserve job lifecycle", err, j.cancels.Load())
		}
	}
}
