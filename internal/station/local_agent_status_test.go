package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/pluginhost"
)

func TestAgentToolStatusIsReadOnly(t *testing.T) {
	f, r := comfyDeploymentFixture(t)
	record, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	tools := f.handler.chat.projectTools
	tools.comfy = &syntheticLocalComfy{root: r.Workflows, fish: record.FishID}
	_, home := f.request("GET", "/api/local/home", nil, false)
	registry := filepath.Join(home["directory"].(string), "templates", "comfyui", localComfyWorkflowRegistryFile)
	absent := func() {
		t.Helper()
		if _, err := os.Lstat(registry); !os.IsNotExist(err) {
			t.Fatal("status touched personal workflow registry", err)
		}
	}
	absent()
	agent := &localToolSet{access: &localWorkspaceAccess{home: f.handler.home}, projectTools: tools}
	reply, err := agent.callStationLifecycle(t.Context(), "station_tool_manage", json.RawMessage(`{"action":"status","tool_id":"comfyui"}`))
	if err != nil || strings.Contains(reply, `"workflows"`) || !strings.Contains(reply, `"backends"`) {
		t.Fatal(err, reply)
	}
	absent()
	code, response := f.request("GET", "/api/local/project-tools?view=agent", nil, false)
	raw, _ := json.Marshal(response)
	if code != 200 || !strings.Contains(string(raw), `"id":"comfyui"`) {
		t.Fatal(code)
	}
	for _, field := range []string{"workflows", "voice_profiles", "speech_voices", "audio_models", "origin", "credential", "key_configured", "reason"} {
		if strings.Contains(string(raw), `"`+field+`":`) {
			t.Fatal("settings field", field)
		}
	}
	absent()
	// The owner's desktop still has the complete setup view.
	view := localProjectToolByID(t, f, "comfyui")
	if view["workflows"] == nil {
		t.Fatal("owner workflow list lost")
	}
	if _, err := os.Stat(registry); err != nil {
		t.Fatal(err)
	}
}

func TestAgentToolStatusAllowlist(t *testing.T) {
	v := localProjectToolView{ID: "test", Name: "Test", Reason: "synthetic-secret", Installed: true, Revision: 2, DependenciesReady: true, Authorized: true, Backends: []pluginhost.ToolBackendView{
		{Name: "视觉观察", Kind: "api", State: "configured", Origin: "https://synthetic-secret.invalid", Model: "synthetic-secret", Scope: "synthetic-secret", Credential: "api_key", KeyConfigured: true},
		{Name: "synthetic-secret", State: "synthetic-secret", Kind: "synthetic-secret"},
	}}
	raw, _ := json.Marshal(agentProjectTools([]localProjectToolView{v}))
	short, _ := json.Marshal(compactProjectToolStatus([]localProjectToolView{v}))
	if strings.Contains(string(raw)+string(short), "synthetic-secret") || strings.Contains(string(raw), "api_key") || !strings.Contains(string(raw), `"state":"configured"`) || !strings.Contains(string(raw), `"authorized":true`) {
		t.Fatal("projection", string(raw))
	}
}
