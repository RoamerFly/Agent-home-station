package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
)

func TestProjectPublicInputRequiresBothGrantsAndPersistsVerifiedInput(t *testing.T) {
	f, p := trustedAgent(t)
	raw := json.RawMessage(`{"url":"https://data.example/rates","max_bytes":2500,"timeout_seconds":6}`)
	if p.agentToolEnabled(projectPublicInputName) {
		t.Fatal("tool appeared without either grant")
	}
	installProjectPluginFixture(t, p)
	if p.agentToolEnabled(projectPublicInputName) {
		t.Fatal("workspace permission alone was accepted")
	}
	installPublicWebFixture(t, f)
	f.manager.mcp.Enabled, f.manager.mcp.WebFetchEnabled = true, true
	body := []byte("<table><tr><td>测试</td></tr></table>\n")
	calls, revoke := 0, false
	p.webPageReader = func(_ context.Context, url string, maximum int64, timeout time.Duration) ([]byte, string, string, error) {
		calls++
		if url != "https://data.example/rates" || maximum != 2500 || timeout != 6*time.Second {
			t.Fatal(url, maximum, timeout)
		}
		if revoke {
			f.manager.mu.Lock()
			f.manager.mcp.WebFetchEnabled = false
			f.manager.mu.Unlock()
		}
		return body, "text/html; charset=utf-8", url, nil
	}
	if !p.agentToolEnabled(projectPublicInputName) {
		t.Fatal("tool unavailable with both grants")
	}
	output, err := p.callAgent(t.Context(), projectPublicInputName, raw)
	var receipt publicInputReceipt
	if err != nil || json.Unmarshal([]byte(output), &receipt) != nil || strings.Contains(output, "测试") {
		t.Fatal(output, err)
	}
	expected := sha256.Sum256(body)
	directory := filepath.Join(p.executionContext().Conversation, "scratch", "public-input")
	if filepath.Dir(receipt.Path) != directory || receipt.SHA256 != hex.EncodeToString(expected[:]) || receipt.MaxBytes != 2500 || receipt.FetchedAt.IsZero() {
		t.Fatal(receipt)
	}
	if runtime.GOOS == "windows" && !strings.HasPrefix(receipt.ProcessPath, `\\?\`) {
		t.Fatal("missing Windows extended path for process arguments", receipt)
	}
	data, err := os.ReadFile(receipt.Path)
	var saved struct {
		publicInputReceipt
		Body string
	}
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Body != string(body) || saved.SHA256 != receipt.SHA256 {
		t.Fatal("original response and provenance were not saved", err)
	}
	revoke = true
	if _, err := p.callAgent(t.Context(), projectPublicInputName, raw); err == nil {
		t.Fatal("revoked read authorization was accepted")
	}
	files, err := os.ReadDir(directory)
	if err != nil || len(files) != 1 || calls != 2 {
		t.Fatal("revocation must not create a second file", calls, err)
	}
}

func TestPublicShareReadFailureKeepsStageAndAvoidsReplayingRejection(t *testing.T) {
	cases := []struct {
		status int
		want   string
		retry  bool
	}{
		{412, "share_public_cooldown", false},
		{429, "share_public_cooldown", false},
		{401, "share_public_access_denied", false},
		{404, "share_public_source_missing", false},
		{503, "share_public_network_temporary", true},
	}
	for _, tc := range cases {
		err := &mcptools.WebError{Code: "http_status", Stage: "http_status", Status: tc.status}
		failure := diagnosePublicShareRead(err)
		if failure.code != tc.want || failure.status != tc.status || failure.stage != "http_status" || sharedVideoReadReason(failure) != tc.want {
			t.Fatal(failure, tc)
		}
		payload, _ := json.Marshal(map[string]string{"error": failure.code})
		if retryablePublicShareJob(pluginhost.Job{State: "failed", Result: payload}) != tc.retry {
			t.Fatal("wrong retry policy", tc)
		}
	}
	for _, stage := range []pluginhost.JobFailureStage{pluginhost.JobFailureValidation, pluginhost.JobFailureAuthority} {
		if retryablePublicShareJob(pluginhost.Job{ID: "previous", State: "needs_review", Diagnostic: &pluginhost.JobDiagnostic{Stage: stage}}) {
			t.Fatal("authority or parser failure retried", stage)
		}
	}
	f, p, job, ctx := publicPolicyFixture(t, false, 4)
	p.read = func(context.Context, string, int64, time.Duration) ([]byte, string, string, error) {
		return nil, "", "", &mcptools.WebError{Code: "http_status", Stage: "http_status", Status: 412}
	}
	args, _ := json.Marshal(map[string]any{"url": p.message.Link.URL, "max_bytes": 1024, "timeout_seconds": 2})
	reply, err := p.Service(ctx, job, pluginhost.Capability{}, "wechat/http_read", args)
	if err != nil || !strings.Contains(string(reply), "share_public_cooldown") {
		t.Fatal(string(reply), err)
	}
	for _, log := range f.manager.Logs() {
		if log.ToolCode == "share_public_cooldown" && log.ToolStage == "http_status" && log.ToolHTTPStatus == 412 {
			return
		}
	}
	t.Fatal("missing recorded stage and status")
}
