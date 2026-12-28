package station

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	catalog "wechat-bot/connected-apps"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/mcptools"
)

func TestWorkManagementCatalog(t *testing.T) {
	for _, id := range catalog.IDs() {
		caps, err := catalog.ManagementCapabilities(id)
		if err != nil || len(caps) == 0 {
			t.Fatal(id, err)
		}
		for _, v := range caps {
			if strings.HasPrefix(v.ID, "authorization.") || strings.HasPrefix(v.ID, "publication.") && v.ID != "publication.reconciliation" {
				t.Fatal(v.ID)
			}
		}
	}
	for _, op := range []string{"submit", "resume", "approve", "publish", "oauth", "upload", "other"} {
		if apphost.WorkManagementAction(op) {
			t.Fatal(op)
		}
	}
	for _, op := range []string{"list", "draft", "cancel", "status", "reconcile"} {
		if !apphost.WorkManagementAction(op) {
			t.Fatal(op)
		}
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	ts := noticeToolSet(t, f, "management-only", true)
	list, err := ts.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list {
		if tool.Name == localPublicationToolName && strings.Contains(string(tool.InputSchema), "connection_id") {
			t.Fatal("targets still offered")
		}
	}
	if code, _ := f.request("POST", "/api/local/publications/review", map[string]any{}, true); code != 403 {
		t.Fatal(code)
	}
	if code, _ := f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_publish", "allow_publish": true}, true); code != 403 {
		t.Fatal(code)
	}
	for _, action := range []string{"submit", "resume"} {
		if code, _ := f.request("POST", "/api/local/publications", map[string]any{"action": action, "job_id": strings.Repeat("a", 64)}, true); code != 403 {
			t.Fatal(code)
		}
	}
}
func TestWorkManagementCompatibilityProjection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/status" {
			t.Error("unexpected request")
		}
		_, _ = w.Write([]byte(`{"native":{"authenticated":true,"connection":"online"},"bot":{"state":"running"},"account_name":"private"}`))
	}))
	defer server.Close()
	s := &localProjectTools{home: &localHomeService{dataDir: t.TempDir()}, legacyClient: &legacyToolClient{base: server.URL, client: server.Client()}}
	v := s.compatibilityWechat(t.Context())
	data, _ := json.Marshal(v)
	if v == nil || !v.Online || !v.BotRunning || strings.Contains(string(data), "private") {
		t.Fatal(string(data))
	}
}
func TestWorkManagementRestrictedWechat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"native":{"authenticated":true,"connection":"auth_required"},"bot":{"state":"running"}}`))
	}))
	defer server.Close()
	s := &localProjectTools{home: &localHomeService{dataDir: t.TempDir()}, legacyClient: &legacyToolClient{base: server.URL, client: server.Client()}}
	if v := s.compatibilityWechat(t.Context()); v == nil || v.Online || !v.AuthRequired || !v.BotRunning {
		t.Fatal(v)
	}
}

func TestWorkManagementCounters(t *testing.T) {
	var a toolActivity
	a.observe("owner", []mcptools.Tool{{Name: "server_read"}})
	a.record("owner", "", "secret", time.Second, 4, nil)
	a.record("owner", "", "server_read", time.Second, 12, context.Canceled)
	rows := a.snapshot("owner")
	if len(rows) != 1 || rows[0].Failed != 1 || rows[0].Milliseconds != 1000 || rows[0].Result != "cancelled" || len(a.snapshot("another")) > 0 {
		t.Fatal(rows)
	}
}
