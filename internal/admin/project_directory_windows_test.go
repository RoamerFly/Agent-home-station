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

// Use the installed MCP adapter and the Windows sandbox, with temporary
// workspaces only. No native login, model, or network access is needed.
func TestProjectDirectoryWindowsProcess(t *testing.T) {
	python := os.Getenv("WECHAT_PLUGIN_TEST_PYTHON")
	if python == "" {
		t.Skip("set WECHAT_PLUGIN_TEST_PYTHON to a packaged windows-python-cli/python.exe")
	}
	python, err := filepath.Abs(python)
	if err != nil {
		t.Fatal(err)
	}
	_, pair := managedAccountPair(t)
	p := pair[0]
	trace := p.trace
	workspace := func() string {
		task, e := p.artifactTaskKey("")
		if e != nil {
			t.Fatal(e)
		}
		_, out, e := p.artifactTaskPaths(task)
		if e != nil {
			t.Fatal(e)
		}
		return filepath.Dir(out)
	}
	other := filepath.Join(workspace(), "other.txt")
	if err = os.WriteFile(other, []byte("other task"), 0600); err != nil {
		t.Fatal(err)
	}
	trace.Sender, trace.TraceID = "ordinary-member", "member-sandbox"
	p.SetTrace(trace)
	own := workspace()
	external := t.TempDir()
	public := filepath.Join(p.executionContext().Public, "projects")
	for _, dir := range []string{external, public} {
		if err := os.WriteFile(filepath.Join(dir, "source.txt"), []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	helpers, err := filepath.Abs("../../scripts")
	if err != nil {
		t.Fatal(err)
	}
	pythonw := filepath.Join(filepath.Dir(python), "pythonw.exe")
	cfg := p.manager.agent.config()
	cfg.ExternalReadOnly = []string{external}
	cfg.Host.Windows = &agenthost.WindowsConfig{Pythonw: pythonw, Helper: filepath.Join(helpers, "windows_agent_host.pyw"), Spool: t.TempDir()}
	if err := p.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	store := installProjectPluginFixture(t, p)
	controller, err := pluginruntime.NewController(store, pluginruntime.InstalledExecutor(store, pluginruntime.Options{
		Python: python, Pythonw: pythonw, WindowsHelper: filepath.Join(helpers, "windows_plugin_host.pyw"), RuntimeRoots: []string{filepath.Dir(python)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	p.manager.packageRuntime, p.manager.packageRuntimeReady = controller, true
	t.Cleanup(func() { _ = controller.Close() })
	first := readProjectDirectories(t, p, map[string]any{"limit": 1})
	if first.Execution != "server_windows_process" || first.Next == "" || len(first.Roots) != 1 {
		t.Fatal(first)
	}
	first.expect(t, "wechat_conversation", p.executionContext().Conversation, "list", "read", "search", "write", "edit", "execute")
	rest := readProjectDirectories(t, p, map[string]any{"cursor": first.Next})
	rest.expect(t, "external_project", external, "list", "read", "search")
	rest.expect(t, "public_projects", public, "list", "read", "search")
	rest.expect(t, "wechat_artifact_task", own, "list", "read", "search", "write", "edit", "execute")
	deniedAccountTool(t, p, "server_read", map[string]any{"path": other})
	deniedAccountTool(t, p, "server_write", map[string]any{"path": filepath.Join(filepath.Dir(other), "bad.txt"), "content": "unexpected"})
	script := `import pathlib, sys
try:
    pathlib.Path(sys.argv[1]).read_bytes()
except (PermissionError, FileNotFoundError):
    pass
else:
    raise ValueError("read another task")
for path in sys.argv[2:]:
    directory = pathlib.Path(path)
    if (directory / "source.txt").read_text() != "synthetic":
        raise ValueError("missing read access")
    try:
        (directory / "denied.txt").write_text("unexpected")
    except PermissionError:
        continue
    raise ValueError("unexpected write access")
pathlib.Path("verified.txt").write_text("read-only verified")
print("read-only verified")
`
	accountTool(t, p, "server_write", map[string]any{"path": filepath.Join(own, "check.py"), "content": script})
	start := accountTool(t, p, "server_windows_process", map[string]any{"action": "start", "request_key": "check-read-only", "path": own, "argv": []string{python, "check.py", other, external, public}, "timeout_seconds": 30})
	var job agenthost.Process
	if json.Unmarshal([]byte(start), &job) != nil || job.ID == "" {
		t.Fatal(start)
	}
	deadline := time.Now().Add(45 * time.Second)
	for job.State == "running" && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
		result := accountTool(t, p, "server_windows_process", map[string]any{"action": "status", "id": job.ID})
		if json.Unmarshal([]byte(result), &job) != nil {
			t.Fatal(result)
		}
	}
	if job.State != "completed" || job.ExitCode != 0 || !strings.Contains(job.Output, "read-only verified") {
		t.Fatalf("isolation check failed: %s %s %s", job.State, job.Reason, job.Output)
	}
	for _, dir := range []string{external, public} {
		if _, err := os.Lstat(filepath.Join(dir, "denied.txt")); !os.IsNotExist(err) {
			t.Fatal("unexpected external write", err)
		}
	}
	read := accountTool(t, p, "server_read", map[string]any{"path": filepath.Join(own, "verified.txt")})
	if !strings.Contains(read, "read-only verified") {
		t.Fatal(read)
	}
}
