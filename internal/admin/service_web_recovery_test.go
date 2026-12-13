package admin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/pluginruntime"
)

type webReadRecoveryExecutor struct {
	mode          string
	starts, calls int
}

func (e *webReadRecoveryExecutor) Start(context.Context, pluginhost.Package, pluginhost.Grant) (pluginhost.Session, error) {
	e.starts++
	return &webReadRecoverySession{executor: e, alive: true}, nil
}

type webReadRecoverySession struct {
	executor *webReadRecoveryExecutor
	alive    bool
}

func (s *webReadRecoverySession) Alive() bool                  { return s.alive }
func (s *webReadRecoverySession) Health(context.Context) error { return nil }
func (s *webReadRecoverySession) Close() error                 { s.alive = false; return nil }
func (s *webReadRecoverySession) Call(ctx context.Context, _ pluginhost.Invocation, tool string, raw json.RawMessage) (json.RawMessage, error) {
	e := s.executor
	e.calls++
	if e.mode == "invalid" {
		return json.RawMessage(`{}`), nil
	}
	if e.mode == "http" {
		return json.RawMessage(`{"ok":false,"error":"http_status"}`), nil
	}
	if e.calls == 1 || e.mode == "twice" {
		s.alive = e.mode == "runtime_alive"
		return nil, errors.New("synthetic process crash")
	}
	if tool != "web.read" || !strings.Contains(string(raw), "https://example.test/recovery") {
		return nil, errors.New("recovery changed original request")
	}
	const url = "https://example.test/recovery"
	const text = "recovered source"
	request, _ := json.Marshal(map[string]any{"url": url, "max_bytes": 2 << 20, "timeout_seconds": 20})
	reply, err := pluginruntime.InvokeHostService(ctx, "wechat/http_read", request)
	if err != nil || !strings.Contains(string(reply), `"ok":true`) {
		return nil, errors.New("test recovery could not verify the original page")
	}
	result := serviceWebResult{
		OK: true, Untrusted: true, URL: url, Text: text, SHA: strings.Repeat("a", 64),
		TotalCharacters: len(text), ReturnedCharacters: len(text), RequestedLimit: 10000, Complete: true,
		ReadCoverage: &serviceWebReadCoverage{Kind: "page_body", EndOffset: len(text), TotalCharacters: len(text), Complete: true, Excerpt: text},
	}
	return json.Marshal(result)
}

func TestPublicWebReadRecoveryOnlyReplaysInterruptedReadOnce(t *testing.T) {
	for _, mode := range []string{"read", "twice", "search", "invalid", "http", "runtime_alive"} {
		t.Run(mode, func(t *testing.T) {
			f, p := trustedAgent(t)
			store, _ := installPublicWebFixture(t, f)
			exec := &webReadRecoveryExecutor{mode: mode}
			controller, err := pluginruntime.NewController(store, exec)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = controller.Close() })
			f.manager.packageRuntime, f.manager.packageRuntimeReady = controller, true
			f.manager.mcp.Enabled, f.manager.mcp.WebFetchEnabled, f.manager.mcp.WebSearchEnabled = true, true, true
			name, args := "web_fetch", json.RawMessage(`{"url":"https://example.test/recovery"}`)
			if mode == "search" {
				name, args = "web_search", json.RawMessage(`{"query":"synthetic query"}`)
			}
			p.webPageReader = func(_ context.Context, url string, _ int64, _ time.Duration) ([]byte, string, string, error) {
				return []byte("recovered source"), "text/plain", url, nil
			}
			first, err := p.callInstalledWeb(t.Context(), name, args)
			want := 1
			if mode == "read" || mode == "twice" {
				want = 2
			}
			if exec.calls != want || exec.starts != want || (err == nil) != (mode == "read") {
				t.Fatal("wrong first dispatch or recovery", exec.calls, exec.starts, err)
			}
			second, err := p.callInstalledWeb(t.Context(), name, args)
			if exec.calls != want || (err == nil) != (mode == "read") {
				t.Fatal("second call replayed a terminal or uncertain result", exec.calls, err)
			}
			if mode == "read" {
				var firstResult, secondResult pluginruntime.CallResult
				if json.Unmarshal([]byte(first), &firstResult) != nil || json.Unmarshal([]byte(second), &secondResult) != nil ||
					firstResult.Job.State != "completed" || !strings.Contains(string(firstResult.Job.Result), "recovered source") ||
					secondResult.Job.ID != firstResult.Job.ID || !secondResult.Reused {
					t.Fatal("verified read not reused", first, second)
				}
				diagnostics, err := p.callDiagnostics(t.Context(), json.RawMessage(`{}`))
				if err != nil || !strings.Contains(diagnostics, firstResult.Job.ID) || !strings.Contains(diagnostics, "continue_same_source") {
					t.Fatal("missing recovery diagnostics", diagnostics, err)
				}
			}
			page, err := store.Jobs(t.Context(), "web-search", 0, 10)
			if err != nil || len(page.Items) != want {
				t.Fatal("unexpected saved jobs", len(page.Items), err)
			}
		})
	}
}

func TestRateProjectHintIsSharedAcrossAuthorizedGroupsAndOnlyWhenRegistered(t *testing.T) {
	f, p := trustedAgent(t)
	installProjectPluginFixture(t, p)
	installPublicWebFixture(t, f)
	f.manager.mcp.Enabled, f.manager.mcp.WebFetchEnabled = true, true
	c := f.manager.agent.config()
	c.Host.Mode = "full"
	if err := f.manager.agent.save(c); err != nil {
		t.Fatal(err)
	}
	public := p.executionContext().Public
	manifests := filepath.Join(public, "manifests")
	if err := ensureManaged(manifests); err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"test-a@chatroom", "test-b@chatroom"} {
		f.manager.config.GroupRules = append(f.manager.config.GroupRules, GroupRule{ID: group, Mode: "mention"})
	}
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "test-a@chatroom", Sender: "member", IsGroup: true, Text: "美元汇率"})
	if p.hasOfficialRateProject(t.Context()) {
		t.Fatal("unregistered tool exposed")
	}
	if err := os.WriteFile(filepath.Join(manifests, "official-rate.json"), []byte(`{"id":"official-rate","entry":"projects/official-rate"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"test-a@chatroom", "test-b@chatroom"} {
		p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: group, Sender: "member", IsGroup: true, Text: "美元汇率"})
		if got := p.AgentContext(t.Context()); !strings.Contains(got, "project_read(id=official-rate)") {
			t.Fatal("authorized conversation did not get reuse guidance", group, got)
		}
	}
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "test-a@chatroom", Sender: "member", IsGroup: true, Text: "早上好"})
	if p.hasOfficialRateProject(t.Context()) {
		t.Fatal("regular conversation received rate guidance")
	}
	p.SetTrace(companion.Input{Channel: "wechat", Account: "test", Thread: "unapproved@chatroom", Sender: "member", IsGroup: true, Text: "美元汇率"})
	if p.hasOfficialRateProject(t.Context()) {
		t.Fatal("unauthorized conversation received rate guidance")
	}
}
