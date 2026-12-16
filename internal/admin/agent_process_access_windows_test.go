//go:build windows

package admin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/pluginruntime"
)

// Real LPAC processes, isolated MCP and synthetic actors. No live platform.
func TestProjectProcessWindowsAccess(t *testing.T) {
	python := os.Getenv("WECHAT_PLUGIN_TEST_PYTHON")
	if python == "" {
		t.Skip("set WECHAT_PLUGIN_TEST_PYTHON to a packaged windows-python-cli/python.exe")
	}
	python, err := filepath.Abs(python)
	if err != nil {
		t.Fatal(err)
	}
	helpers, err := filepath.Abs("../../scripts")
	if err != nil {
		t.Fatal(err)
	}
	pythonw := filepath.Join(filepath.Dir(python), "pythonw.exe")
	_, pair := managedAccountPair(t)
	p := pair[0]
	m := p.manager
	cfg := m.agent.config()
	cfg.Host.Windows = &agenthost.WindowsConfig{Pythonw: pythonw, Helper: filepath.Join(helpers, "windows_agent_host.pyw"), Spool: t.TempDir()}
	cfg.ExternalReadOnly = []string{t.TempDir()}
	if err = m.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	store := installProjectPluginFixture(t, p)
	controller, err := pluginruntime.NewController(store, pluginruntime.InstalledExecutor(store, pluginruntime.Options{
		Python: python, Pythonw: pythonw, WindowsHelper: filepath.Join(helpers, "windows_plugin_host.pyw"), RuntimeRoots: []string{filepath.Dir(python)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	m.packageRuntime, m.packageRuntimeReady = controller, true
	t.Cleanup(func() { m.processes.Close(); _ = controller.Close() })

	const tool = "server_windows_process"
	type started struct {
		ID     string `json:"id"`
		TaskID string `json:"task_id"`
	}
	start := func(args map[string]any) started {
		t.Helper()
		result := accountTool(t, p, tool, args)
		var r started
		if json.Unmarshal([]byte(result), &r) != nil || r.ID == "" || r.TaskID == "" || strings.Contains(result, "broker_admission") {
			t.Fatal(result)
		}
		return r
	}
	wait := func(id string, ready string) agenthost.Process {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			job, e := m.processes.Status(p.processScope(), id, false)
			if e != nil {
				t.Fatal(e)
			}
			if ready == "" && job.State != "running" {
				return job
			}
			if ready != "" && job.State == "running" {
				if _, e := os.Stat(ready); e == nil {
					return job
				}
			}
			if time.Now().After(deadline) || job.State != "running" {
				t.Fatal("unexpected checkpoint", job.State, job.Output)
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	task := func(r started) agentTask {
		t.Helper()
		v, ok := m.agent.lookupTask(r.TaskID, p.trace.Account, p.trace.Thread)
		if !ok || v.ProcessID != r.ID {
			t.Fatal("watcher missing")
		}
		return v
	}
	owner := p.trace
	script := `print("global-receipt", flush=True)`
	args := map[string]any{"action": "start", "global": true, "request_key": "global-test", "argv": []string{python, "-I", "-c", script}, "timeout_seconds": 30}
	g := start(args)
	done := wait(g.ID, "")
	if done.State != "completed" || done.Admission == "" || !strings.Contains(done.Output, "global-receipt") {
		t.Fatal(done.State, done.Output)
	}
	globalStatus := map[string]any{"action": "status", "id": g.ID, "global": true}
	// Reopen the on-disk process records. No client can supply the private proof.
	m.processes.Close()
	reopened, err := agenthost.OpenJobs(filepath.Join(m.dir, "agent-processes"))
	if err != nil {
		t.Fatal(err)
	}
	m.processes = reopened
	result := accountTool(t, p, tool, globalStatus)
	if !strings.Contains(result, "global-receipt") || strings.Contains(result, done.Admission) {
		t.Fatal(result)
	}
	pageID, err := p.RetainToolOutput(t.Context(), tool, result)
	if err != nil || pageID == "" {
		t.Fatal("retention", err)
	}
	page := map[string]any{"result_id": pageID, "global": true}
	deniedAccountTool(t, p, "tool_output_read", map[string]any{"result_id": pageID})
	if !strings.Contains(accountTool(t, p, "tool_output_read", page), "global-receipt") {
		t.Fatal("missing page")
	}
	for _, action := range []string{"status", "cancel"} {
		deniedAccountTool(t, p, tool, map[string]any{"id": g.ID, "action": action})
	}
	if strings.Contains(accountTool(t, p, tool, map[string]any{"action": "list"}), g.ID) {
		t.Fatal("account-wide job visible in ordinary scope")
	}
	replayed := accountTool(t, p, tool, args)
	var same started
	if json.Unmarshal([]byte(replayed), &same) != nil || same != g || !strings.Contains(replayed, "global-receipt") || !strings.Contains(replayed, `"state":"completed"`) {
		t.Fatal("duplicate submission or stale receipt", replayed)
	}
	// Reusing the same request key in another grant must not start another program.
	args["global"] = false
	deniedAccountTool(t, p, tool, args)
	args["global"] = true
	if len(m.processes.List("")) != 1 {
		t.Fatal("replayed effects")
	}
	if in, e := m.claimProcessTask(task(g), time.Now()); e != nil || in == nil || !strings.Contains(in.Text, "global-receipt") {
		t.Fatal("owner recovery failed", e)
	}

	// A package revision change alone must invalidate historical output,
	// even when the new installation has all the same permissions.
	pkg, err := store.Installed(t.Context(), projectPluginID)
	if err != nil {
		t.Fatal(err)
	}
	if err = controller.Stop(t.Context(), projectPluginID, pkg.Revision); err != nil {
		t.Fatal(err)
	}
	off, err := store.Installed(t.Context(), projectPluginID)
	if err != nil {
		t.Fatal(err)
	}
	if err = controller.Start(t.Context(), projectPluginID, off.Revision); err != nil {
		t.Fatal(err)
	}
	if list := accountTool(t, p, tool, map[string]any{"action": "list", "global": true}); strings.Contains(list, g.ID) {
		t.Fatal("re-enabled package exposed stale record")
	}
	deniedAccountTool(t, p, tool, globalStatus)
	deniedAccountTool(t, p, "tool_output_read", page)
	deniedAccountTool(t, p, tool, args)
	member := owner
	member.Sender, member.TraceID = "member-a", "member-request"
	p.SetTrace(member)
	dir := p.executionContext().Conversation
	long := func(key string) started {
		t.Helper()
		code := `import pathlib,time; print("private-running",flush=True); pathlib.Path("` + key + `").write_text("started"); time.sleep(40)`
		r := start(map[string]any{"action": "start", "request_key": key, "argv": []string{python, "-I", "-c", code}, "timeout_seconds": 60})
		wait(r.ID, filepath.Join(dir, key))
		return r
	}
	c := long("cancel-me")
	other := member
	other.Sender = "member-b"
	p.SetTrace(other)
	deniedAccountTool(t, p, tool, map[string]any{"action": "cancel", "id": c.ID})
	deniedAccountTool(t, p, "agent_task", map[string]any{"id": c.TaskID, "checkpoint": "stop", "state": "cancelled"})
	if _, ok := p.visibleTaskRecord(task(c)); ok {
		t.Fatal("other member saw watcher")
	}
	other = member
	other.Thread = "other@chatroom"
	p.SetTrace(other)
	deniedAccountTool(t, p, tool, map[string]any{"action": "status", "id": c.ID})
	p.SetTrace(member)
	if job, e := m.processes.Status(p.processScope(), c.ID, false); e != nil || job.State != "running" {
		t.Fatal("other member cancelled job")
	}
	accountTool(t, p, "agent_task", map[string]any{"id": c.TaskID, "checkpoint": "stop", "state": "cancelled"})
	if job := wait(c.ID, ""); job.State != "cancelled" {
		t.Fatal("task cancellation did not stop worker", job.State)
	}
	r := long("revoke-me")
	before := accountTool(t, p, tool, map[string]any{"action": "list"})
	if !strings.Contains(before, r.ID) || !strings.Contains(before, c.ID) {
		t.Fatal("own process list incomplete")
	}
	id, err := p.RetainToolOutput(t.Context(), tool, before)
	if err != nil || id == "" {
		t.Fatal(err)
	}
	settings := m.agent.config()
	settings.ExternalReadOnly = nil
	if err = m.agent.save(settings); err != nil {
		t.Fatal(err)
	}
	if job := wait(r.ID, ""); job.State != "cancelled" || job.Admission != "" || job.Output != "" {
		t.Fatal("revoked job retained output", job.State, job.Output)
	}
	if in, e := m.claimProcessTask(task(r), time.Now()); e != nil || in != nil || task(r).State != "cancelled" {
		t.Fatal("revoked watcher", e)
	}
	deniedAccountTool(t, p, tool, map[string]any{"action": "status", "id": r.ID})
	deniedAccountTool(t, p, "tool_output_read", map[string]any{"result_id": id})
	deniedAccountTool(t, p, tool, map[string]any{"action": "status", "id": c.ID})
	if len(m.processes.List("")) != 3 {
		t.Fatal("stale start was replayed")
	}
}
