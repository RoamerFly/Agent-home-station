package admin

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/billing"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
)

type readyJournalNative struct{ *fakeNative }

func (*readyJournalNative) Ready() bool { return true }
func TestMCPReloadRetainsPrivateProviderCredential(t *testing.T) {
	f := setup(t)
	f.login()
	f.manager.native = &readyJournalNative{f.native}
	config := defaults()
	config.Enabled = true
	config.Companion.Enabled = true
	config.APIKey = "private-reload-key-not-returned"
	f.manager.mu.Lock()
	f.manager.config = config
	f.manager.mu.Unlock()
	if code, _, _ := f.request("POST", "/api/mcp", mcpDefaults(), true, true); code != 200 {
		t.Fatal("save", code)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state := f.manager.BotStatus().State
		if state == "error" {
			t.Fatal("reload started from credential-redacted view")
		}
		if state == "running" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if f.manager.BotStatus().State != "running" {
		t.Fatal("worker did not recover")
	}
	data, err := os.ReadFile(filepath.Join(f.dir, "provider-key"))
	if err != nil || string(data) != config.APIKey {
		t.Fatal("runtime credential lost")
	}
	if _, data, _ := f.request("GET", "/api/config", nil, false, false); bytes.Contains(data, []byte(config.APIKey)) {
		t.Fatal("credential exposed")
	}
}
func TestMessageJournalPersistsOwnerRequestedContentAndSources(t *testing.T) {
	f := setup(t)
	f.login()
	f.manager.config.GroupRules = []GroupRule{{ID: "room@chatroom", Name: "测试日志群", Mode: "mention"}}
	f.manager.config.APIKey = "private-credential-to-redact"
	f.manager.record(bot.Record{Event: "message_received", Category: "received", ThreadID: "room@chatroom", Content: "收到的正文 private-credential-to-redact", Sender: "sender", Status: "received"})
	f.manager.record(bot.Record{Event: "message_sent", Category: "sent", ThreadID: "filehelper", Content: "发送的正文", Status: "accepted", Origin: "bot"})
	copy, err := NewManager(f.dir, "", f.native)
	if err != nil {
		t.Fatal(err)
	}
	defer copy.Close()
	entries := copy.Logs()
	if len(entries) != 2 || entries[0].Source != "测试日志群" || entries[1].Content != "发送的正文" {
		t.Fatal("journal lost source/content")
	}
	if bytes.Contains([]byte(entries[0].Content), []byte(f.manager.config.APIKey)) {
		t.Fatal("configured provider key recorded")
	}
	code, data, _ := f.request("GET", "/api/logs", nil, false, false)
	if code != 200 || !bytes.Contains(data, []byte("收到的正文")) || !bytes.Contains(data, []byte("source_kind")) {
		t.Fatal("missing message activity API")
	}
}

func TestModelAttemptDiagnosticsPersistThroughJournalAPIAndRestart(t *testing.T) {
	f := setup(t)
	f.login()
	f.manager.record(bot.Record{Event: "model_failed", Category: "error", ThreadID: "room@chatroom", MessageID: "failed-request", Reason: "model_service_unavailable", Status: "failed", ModelHTTPStatus: 503, ModelAttempts: 2, ModelMaxAttempts: 2, ModelStage: "http_status", ModelRetryDelayMS: 1000, DurationMS: 2000})
	copy, err := NewManager(f.dir, "", f.native)
	if err != nil {
		t.Fatal(err)
	}
	defer copy.Close()
	entries := copy.Logs()
	if len(entries) != 1 || entries[0].ModelAttempts != 2 || entries[0].ModelHTTPStatus != 503 || entries[0].ModelStage != "http_status" {
		t.Fatal("persisted diagnostics missing", entries)
	}
	code, data, _ := f.request("GET", "/api/logs", nil, false, false)
	if code != 200 || !bytes.Contains(data, []byte(`"model_attempts":2`)) || !bytes.Contains(data, []byte(`"model_http_status":503`)) {
		t.Fatal("API stripped request diagnostics", code)
	}
}

func TestFullExecutionContentSurvivesRestartAndArchive(t *testing.T) {
	f := setup(t)
	f.login()
	f.manager.config.APIKey = "synthetic-secret"
	body := strings.Repeat("画面观察与语音转录完整内容。", 1000) + "最后一句 synthetic-secret"
	want := strings.ReplaceAll(body, "synthetic-secret", "[已隐藏密钥]")
	f.manager.record(bot.Record{Event: "tool_completed", Content: body, MessageID: "synthetic-full"})
	if f.manager.storageError != "" {
		t.Fatal(f.manager.storageError)
	}
	if f.manager.journal[0].ContentRef == "" {
		t.Fatal("full body was not persisted")
	}
	copy, err := NewManager(f.dir, "", f.native)
	if err != nil {
		t.Fatal(err)
	}
	defer copy.Close()
	if got := copy.Logs()[0].Content; got != want {
		t.Fatal("restart lost full content")
	}
	code, data, _ := f.request("GET", "/api/logs", nil, false, false)
	if code != 200 || !bytes.Contains(data, []byte("最后一句 [已隐藏密钥]")) {
		t.Fatal("API truncated full content", code)
	}
	if err := copy.commitJournalArchive(nil, copy.journal); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(f.dir, "archive", "activity", activityScope(), "*.json.gz"))
	if len(matches) != 1 {
		t.Fatal("missing archive", matches)
	}
	id := strings.TrimSuffix(filepath.Base(matches[0]), ".json.gz")
	rows, err := copy.archiveLogs(id)
	if err != nil || len(rows) != 1 || rows[0].Content != want {
		t.Fatal("archive lost full body", err)
	}
}

func TestModelDiagnosticsHideCredentialsBeforeStorage(t *testing.T) {
	f := setup(t)
	f.login()
	const key = "synthetic-sensitive-credential"
	f.manager.mu.Lock()
	f.manager.config.APIKey = key
	f.manager.mu.Unlock()
	failure := &companion.ReviewFailure{Code: "test", Detail: key, ViolationKinds: []string{key}, Request: &deepseek.Diagnostics{Stage: key, ProtocolCode: key}}
	f.manager.record(bot.Record{Event: "model_failed", ThreadID: "thread", MessageID: "test", Content: key, ToolArgs: strings.Repeat("X", 500) + key,
		DecisionNote: key, TargetURL: "https://synthetic.invalid/" + key, ToolCode: key, ToolStage: key, Effect: key, ReviewFailure: failure,
		UsagePurpose: key, UsageModel: key, ModelFinishReason: key, ModelProtocolCode: key, ModelStage: key, ModelAttempts: 2})
	if failure.Detail != key || failure.ViolationKinds[0] != key || failure.Request.ProtocolCode != key {
		t.Fatal("mutated caller-owned diagnostics")
	}
	f.manager.mu.Lock()
	f.manager.config.APIKey = "synthetic-rotated-credential"
	f.manager.mu.Unlock()
	f.manager.recordModelUsageDetail("thread", "test", "tool", "id", billing.ModelConfig{APIKey: key}, deepseek.Usage{Model: key, Purpose: key, Reported: true, Input: 7})
	disk, err := os.ReadFile(filepath.Join(f.dir, "activity.json"))
	if err != nil {
		t.Fatal(err)
	}
	code, body, res := f.request("GET", "/api/logs", nil, false, false)
	if code != 200 || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(code)
	}
	for _, data := range [][]byte{disk, body} {
		if bytes.Contains(data, []byte(key)) || bytes.Contains(data, []byte("synthetic-se")) || !bytes.Contains(data, []byte(`"model_attempts":2`)) || !bytes.Contains(data, []byte(`"input_tokens":7`)) {
			t.Fatal("unredacted credential or lost metrics")
		}
	}
	f.manager.mu.Lock()
	f.manager.journal[0].DecisionNote = f.manager.config.APIKey
	f.manager.mu.Unlock()
	current, _ := json.Marshal(f.manager.Logs())
	if bytes.Contains(current, []byte("synthetic-rotated-credential")) {
		t.Fatal("legacy entry exposed current credential")
	}
}
