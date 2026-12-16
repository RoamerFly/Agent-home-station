package admin

import (
	"encoding/json"
	"strings"
	"testing"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/localasr"
)

func TestASRDiagnosticsReportsPluginConfigurationAndLiveReadiness(t *testing.T) {
	f, native, policy, ctx := transcriptionFixture(t, false)
	config := f.manager.agent.config()
	config.Enabled = true
	config.OwnerIDs = []string{native.msg.SenderID}
	config.PrivilegedThreads = []string{native.msg.ThreadID}
	if err := f.manager.agent.save(config); err != nil {
		t.Fatal(err)
	}
	p := &permittedTools{manager: f.manager, trace: companion.Input{Channel: "wechat", Account: "test", Thread: native.msg.ThreadID, Sender: native.msg.SenderID}}
	{
		legacySpeechFixture := readLegacySpeechTestConfig(t, f.manager)
		legacySpeechFixture.ASREnabled = false
		legacySpeechFixture.ASRModel = "stale-legacy-model"
		legacySpeechFixture.ASRBackend = "local_then_bailian"
		legacySpeechFixture.ASRLocalModel = "stale-legacy-local-profile"
		writeLegacySpeechMigrationFixture(t, f.manager, legacySpeechFixture)
	}
	assert := func(ready bool) {
		t.Helper()
		raw, err := p.callDiagnostics(ctx, json.RawMessage(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Plugin  string `json:"asr_plugin"`
			Ready   bool   `json:"asr_enabled"`
			Backend string `json:"asr_backend"`
			Model   string `json:"asr_model"`
		}
		if json.Unmarshal([]byte(raw), &result) != nil || result.Plugin != "media-understanding" || result.Ready != ready || result.Backend != "remote" || result.Model != "synthetic-asr" || strings.Contains(raw, "synthetic-asr-key") || strings.Contains(raw, "stale-legacy") {
			t.Fatal("diagnostics used stale settings or exposed credentials", raw)
		}
	}
	assert(true)
	installed, err := policy.store.Installed(ctx, localasr.PluginID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = policy.store.SetEnabled(ctx, localasr.PluginID, installed.Revision, false); err != nil {
		t.Fatal(err)
	}
	assert(false)
}

func TestASRDiagnosticsGroupFiltersBeforePaging(t *testing.T) {
	f, _, _, ctx := transcriptionFixture(t, false)
	m := f.manager
	const thread = "diagnostics@chatroom"
	m.config.GroupRules = append(m.config.GroupRules, GroupRule{ID: thread, Mode: "mention"})
	cfg := m.agent.config()
	cfg.Enabled = true
	cfg.Host.Mode = "files"
	if err := m.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	p := &permittedTools{manager: m, trace: companion.Input{Channel: "wechat", Account: "test", Thread: thread, Sender: "alice", IsGroup: true}}
	for _, sender := range []string{"alice", "bob", ""} {
		m.record(bot.Record{Event: "tool_call_failed", Sender: sender, ThreadID: thread, Tool: "synthetic", ToolCode: "sk-secret", MessageID: "request-" + sender, Reason: "private-data"})
	}
	raw, err := p.callDiagnostics(ctx, json.RawMessage(`{"limit":1}`))
	if err != nil || !strings.Contains(raw, "request-alice") || !strings.Contains(raw, `"total":1`) {
		t.Fatal("missing own record", raw, err)
	}
	for _, v := range []string{"bob", "private-data", "synthetic-asr", "asr_model", "asr_local_model", "asr_backend", "sk-secret"} {
		if strings.Contains(raw, v) {
			t.Fatalf("exposed %s", v)
		}
	}
	if err := p.validatePage(ctx, retainedToolOutput{Tool: "agent_diagnostics", Result: raw}); err == nil {
		t.Fatal("unversioned diagnostic page allowed")
	}
	reference, err := p.RetainToolOutput(ctx, "agent_diagnostics", raw)
	if err != nil || reference == "" {
		t.Fatal("missing diagnostic page", err)
	}
	p.trace.TaskID = "missing"
	if out, err := p.callDiagnostics(ctx, json.RawMessage(`{}`)); err == nil || out != "" {
		t.Fatal("inactive task read logs")
	}
}
