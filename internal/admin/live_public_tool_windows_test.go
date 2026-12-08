package admin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginruntime"
)

type publicToolProbe struct {
	p        *permittedTools
	calls    map[string]int
	snapshot publicInputReceipt
	project  string
}

func (s *publicToolProbe) SetTrace(in companion.Input) { s.p.SetTrace(in) }
func (s *publicToolProbe) List(ctx context.Context) ([]mcptools.Tool, error) {
	all, err := s.p.List(ctx)
	var out []mcptools.Tool
	for _, tool := range all {
		switch tool.Name {
		case "web_search", "web_fetch", projectPublicInputName, "project_create", "server_status", "server_tools", "server_list", "server_read", "server_write", "server_edit", "server_windows_process":
			out = append(out, tool)
		}
	}
	return out, err
}
func (s *publicToolProbe) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	s.calls[name]++
	result, err := s.p.Call(ctx, name, args)
	if name == "project_create" && err == nil {
		var created struct{ Path string }
		if json.Unmarshal([]byte(result), &created) == nil {
			s.project = created.Path
		}
	}
	if name == projectPublicInputName && err == nil {
		var snapshot publicInputReceipt
		if json.Unmarshal([]byte(result), &snapshot) == nil && snapshot.Path != "" {
			s.snapshot = snapshot
		}
	}
	return result, err
}

// Opt-in real model, public GETs and Windows LPAC. The model authors its own
// parser in a temporary account, which exposes no WeChat submission tools.
func TestLiveAgentAuthorsOfficialRateToolWindows(t *testing.T) {
	admin := os.Getenv("WECHAT_SELF_TOOL_ADMIN")
	python := os.Getenv("WECHAT_PLUGIN_TEST_PYTHON")
	if runtime.GOOS != "windows" || admin == "" || python == "" {
		t.Skip("explicit isolated model and Windows runtime check")
	}
	python, _ = filepath.Abs(python)
	live, err := loadConfig(admin)
	if err != nil {
		t.Fatal(err)
	}
	f, p := trustedAgent(t)
	store := installProjectPluginFixture(t, p)
	_, _ = installPublicWebFixture(t, f)
	pluginHelper, _ := filepath.Abs("../../scripts/windows_plugin_host.pyw")
	brokerHelper, _ := filepath.Abs("../../scripts/windows_agent_host.pyw")
	pythonw := filepath.Join(filepath.Dir(python), "pythonw.exe")
	controller, err := pluginruntime.NewController(store, pluginruntime.InstalledExecutor(store, pluginruntime.Options{
		Python: python, Pythonw: pythonw, WindowsHelper: pluginHelper, RuntimeRoots: []string{filepath.Dir(python)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = controller.Close() })
	f.manager.packageRuntime, f.manager.packageRuntimeReady = controller, true
	cfg := f.manager.agent.config()
	cfg.Host.Mode = "full"
	cfg.TasksEnabled = true
	cfg.Host.Windows = &agenthost.WindowsConfig{Pythonw: pythonw, Helper: brokerHelper, Spool: filepath.Join(f.dir, "probe-command-spool")}
	if err := f.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	f.manager.mcp.Enabled, f.manager.mcp.WebFetchEnabled, f.manager.mcp.WebSearchEnabled = true, true, true
	live.MaxTokens = 8192
	live.ThinkingEnabled = false
	model, err := f.manager.makeModel(live)
	if err != nil {
		t.Fatal(err)
	}
	config := live.sharedCompanion()
	config.Enabled = true
	config.Permissions.Remember = false
	config.QuietStart, config.QuietEnd = "00:00", "00:00"
	engine, err := companion.New(config, f.manager.memory, model, "你是工作站的 Agent。使用获准的真实工具完成任务。")
	if err != nil {
		t.Fatal(err)
	}
	probe := &publicToolProbe{p: p, calls: map[string]int{}}
	engine.Tools = probe
	engine.MaxToolCalls = 28
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	input := companion.Input{Channel: "wechat", Account: "test", Thread: "wxid_owner", Sender: "wxid_owner", TraceID: "author-official-rate-tool", Mode: "direct", Directed: true, MustReply: true, Text: "请你自己做一个可复用的查询小工具。先联网查找中国银行官方发布的外汇牌价，找到第一方页面后用 project_public_input 保存原文快照。用 project_create 在当前会话新建项目 official-rate，在里面用 server_write 自己写 rate.py 和 README.md。用 Python 标准库，命令行 rate.py <快照绝对路径> <货币代码>。先支持 USD 和 EUR。输出 JSON（单行），包含 currency、source_url、published_at（带时区）、buy_cny_per_unit、sell_cny_per_unit、observed_at、stale。注明现汇买卖方向及每百单位换算，检测旧报告与无效数据。用 server_windows_process 启动实际运行并用 status 检查退出码和输出，Python 路径为 " + python + "。采集回执的 path 用于读取文本，process_path 原样传入进程 argv（Windows 长路径）。你可用 server_read 分页查看快照结构。完成后报告真实结果。禁止操作生产资料和发送消息。"}
	input.Source = &companion.SourceRef{MessageID: input.TraceID, ServerID: "isolated-probe", Account: input.Account, Thread: input.Thread, Sender: input.Sender, Integrity: "verified", BodyHash: namedSpeechSHA([]byte(input.Text)), OccurredAt: time.Now().Format(time.RFC3339Nano)}
	decision, err := engine.Respond(ctx, input)
	t.Logf("decision=%s tools=%v", decision.Action, probe.calls)
	if err != nil {
		t.Fatal(err)
	}
	if probe.calls["web_search"] == 0 || probe.snapshot.Path == "" || probe.calls["server_windows_process"] == 0 {
		t.Fatal("missing search, official snapshot or exercise of managed execution")
	}
	if !strings.HasPrefix(probe.snapshot.URL, "https://www.boc.cn/") {
		t.Fatal("expected the bank's own publication, got", probe.snapshot.URL)
	}
	project := probe.project
	if project == "" {
		t.Fatal("no agent-created project")
	}
	report := make(map[string]json.RawMessage)
	for _, currency := range []string{"USD", "EUR"} {
		args, _ := json.Marshal(map[string]any{"action": "start", "path": project, "argv": []string{python, "rate.py", probe.snapshot.ProcessPath, currency}, "request_key": "independent-rate-verification-" + currency, "timeout_seconds": 15})
		run, err := p.callProjectPlugin(ctx, "server_windows_process", args)
		if err != nil {
			t.Fatal(err)
		}
		var process struct {
			ID, State, Output string
			ExitCode          *int `json:"exit_code"`
		}
		if json.Unmarshal([]byte(run), &process) != nil || process.ID == "" {
			t.Fatal("no independent process receipt", run)
		}
		status, _ := json.Marshal(map[string]string{"action": "status", "id": process.ID})
		deadline := time.Now().Add(20 * time.Second)
		for process.State == "running" && time.Now().Before(deadline) {
			time.Sleep(200 * time.Millisecond)
			run, err = p.callProjectPlugin(ctx, "server_windows_process", status)
			if err != nil || json.Unmarshal([]byte(run), &process) != nil {
				t.Fatal(run, err)
			}
		}
		var quote struct {
			Currency    string
			SourceURL   string    `json:"source_url"`
			PublishedAt time.Time `json:"published_at"`
			Buy         float64   `json:"buy_cny_per_unit"`
			Sell        float64   `json:"sell_cny_per_unit"`
		}
		if process.ExitCode == nil || *process.ExitCode != 0 || json.Unmarshal([]byte(process.Output), &quote) != nil || quote.Currency != currency || quote.PublishedAt.IsZero() || quote.SourceURL != probe.snapshot.URL || quote.Buy <= 1 || quote.Sell <= quote.Buy || quote.Sell >= 20 {
			t.Fatalf("%s failed independent check: %s", currency, run)
		}
		report[currency] = json.RawMessage(process.Output)
	}
	if dir := os.Getenv("WECHAT_SELF_TOOL_EVIDENCE"); dir != "" {
		for _, name := range []string{"rate.py", "README.md"} {
			data, err := os.ReadFile(filepath.Join(project, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		data, _ := json.MarshalIndent(map[string]any{"calls": probe.calls, "results": report, "source": probe.snapshot.URL, "sha256": probe.snapshot.SHA256, "wechat_sends": 0}, "", "  ")
		if err := os.WriteFile(filepath.Join(dir, "result.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
