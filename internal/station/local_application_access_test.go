package station

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	biliapp "wechat-bot/connected-apps/bilibili/adapter"
	douyinapp "wechat-bot/connected-apps/douyin/adapter"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
)

func registeredCreatorFixture(t *testing.T, ids ...string) *localHomeFixture {
	t.Helper()
	var registrations []apphost.Registration
	for _, id := range ids {
		switch id {
		case "bilibili":
			registrations = append(registrations, biliapp.New(t.TempDir()).Registration())
		case "douyin":
			registrations = append(registrations, douyinapp.NewWebOnly(nil).Registration())
		default:
			t.Fatal(id)
		}
	}
	registry, err := apphost.New(registrations...)
	if err != nil {
		t.Fatal(err)
	}
	dir, root := filepath.Join(t.TempDir(), "host"), filepath.Join(t.TempDir(), "work")
	handler, err := NewLocalHomeHandlerWithApps(dir, root, "synthetic-local-password", "", registry)
	if err != nil {
		t.Fatal(err)
	}
	f := newLocalAppObservationFixtureWithHandler(t, handler, dir, root)
	initializeDouyinWeb(t, f)
	return f
}

func checkAppTools(t *testing.T, tools *localToolSet, expected ...string) []mcptools.Tool {
	t.Helper()
	all, err := tools.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{localInboxToolName, localInteractionToolName, localLiveToolName, localDouyinRoundsToolName, localDouyinNoticeReplyToolName, localWechatMemoryTool, localDouyinVideoCheckToolName} {
		want := false
		for _, v := range expected {
			if name == v {
				want = true
			}
		}
		if hasTool(all, name) != want {
			t.Errorf("tool %s: expected %t", name, want)
		}
	}
	return all
}

func TestApplicationAccessEmptyAndSingle(t *testing.T) {
	for _, id := range []string{"", "bilibili", "douyin"} {
		t.Run("home-"+id, func(t *testing.T) {
			var f *localHomeFixture
			if id == "" {
				f = localChatFixture(t)
			} else {
				f = registeredCreatorFixture(t, id)
			}
			tools := noticeToolSet(t, f, "check-apps", true)
			var expected []string
			if id == "douyin" {
				expected = []string{localInboxToolName, localInteractionToolName, localWechatMemoryTool, localDouyinVideoCheckToolName}
			}
			all := checkAppTools(t, tools, expected...)
			if !hasTool(all, localPublicationToolName) {
				t.Fatal("lost private draft management")
			}
			for _, tool := range all {
				if id == "" && tool.Name == localPublicationToolName {
					raw, _ := json.Marshal(tool)
					if strings.Contains(string(raw), "submit") || strings.Contains(string(raw), "connection_id") {
						t.Fatalf("platform fields in private drafts: %s", raw)
					}
				}
			}
			for _, app := range []string{"douyin", "bilibili"} {
				for _, url := range []string{"/workbench/" + app, "/?workbench=" + app} {
					rec := httptest.NewRecorder()
					f.handler.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
					want := http.StatusNotFound
					if id == app {
						want = 200
					}
					if rec.Code != want {
						t.Fatalf("%s: %d want %d", url, rec.Code, want)
					}
				}
				if app == id {
					continue
				}
				if code, _ := f.request("POST", "/api/local/chat", map[string]any{"app_id": app, "workbench": true, "request_id": "missing-" + app, "text": "no platform"}, true); code != 409 {
					t.Fatalf("missing scope: %d", code)
				}
				if code, _ := f.request("GET", "/api/local/chat?app_id="+app, nil, false); code != 200 {
					t.Fatal("lost owner history", code)
				}
				if result, err := tools.Call(t.Context(), localAppObservationToolName, json.RawMessage(`{"action":"persona","app_id":"`+app+`"}`)); err == nil || result != "" {
					t.Fatal("read missing persona")
				}
			}
		})
	}
}

func TestApplicationAccessPauseDetachAndGrantRevocation(t *testing.T) {
	f, _, _ := syntheticNoticeFixture(t, true, biliapp.New(t.TempDir()).Registration())
	tools := noticeToolSet(t, f, "switch-douyin", true)
	checkAppTools(t, tools, localInboxToolName, localInteractionToolName, localDouyinRoundsToolName, localDouyinNoticeReplyToolName, localWechatMemoryTool, localDouyinVideoCheckToolName)
	view := setSyntheticNoticeAgent(t, f, false)
	checkAppTools(t, tools, localInboxToolName, localInteractionToolName, localWechatMemoryTool, localDouyinVideoCheckToolName)
	if _, err := tools.Call(t.Context(), localDouyinRoundsToolName, json.RawMessage(`{"action":"works"}`)); err == nil {
		t.Fatal("revoked rounds")
	}
	for _, op := range []string{"pause", "detach"} {
		var code int
		code, view = f.request("POST", localDouyinWebRoute, map[string]any{"action": op, "revision": view["revision"]}, true)
		if code != 200 {
			t.Fatal(op, code, view)
		}
		checkAppTools(t, tools)
		for _, name := range []string{localAppObservationToolName, localWechatMemoryTool, localInboxToolName} {
			action := map[string]string{localAppObservationToolName: "persona", localWechatMemoryTool: "sources", localInboxToolName: "read"}[name]
			if out, err := tools.Call(t.Context(), name, json.RawMessage(`{"action":"`+action+`","app_id":"douyin"}`)); err == nil || out != "" {
				t.Fatal("stale access", name, out, err)
			}
		}
		if out, err := tools.Call(t.Context(), localAppObservationToolName, json.RawMessage(`{"action":"persona","app_id":"bilibili"}`)); err != nil || out == "" {
			t.Fatal("unrelated application lost", err)
		}
		state := f.handler.chat.applicationSwitch("douyin")
		if op == "pause" && state != "off" || op == "detach" && state != "not_registered" {
			t.Fatal(state)
		}
		if !f.handler.home.workbenchMounted("douyin") {
			t.Fatal("lost owner recovery controls")
		}
	}
}

func TestApplicationAccessPauseDuringGeneration(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili")
	chat := f.handler.chat
	roles := localAppPersonaStore{dir: f.dir}
	saved, err := roles.Save("bilibili", localAppPersona{Persona: "合成工作台角色"})
	if err != nil {
		t.Fatal(err)
	}
	tools := noticeToolSet(t, f, "read-role", true)
	if _, err := tools.Call(t.Context(), localAppObservationToolName, json.RawMessage(`{"action":"persona","app_id":"bilibili"}`)); err != nil {
		t.Fatal(err)
	}
	saved.Persona = "合成修改"
	if _, err := roles.Save("bilibili", saved); err != nil {
		t.Fatal(err)
	}
	if err := tools.ValidateGenerationSources(t.Context()); err == nil {
		t.Fatal("stale role accepted")
	}
	calls := 0
	chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(context.Context, string, []map[string]string) (string, error) {
			calls++
			app := chat.home.biliWorkbench.app
			power, err := app.Power()
			if err != nil {
				return "", err
			}
			if _, err := app.SetPower(power.Revision, false); err != nil {
				return "", err
			}
			return `{"action":"reply","messages":["stale-reply"]}`, nil
		}), nil
	}
	request := map[string]any{"app_id": "bilibili", "workbench": true, "request_id": "pause-creator", "text": "测试暂停"}
	if code, _ := f.request("POST", "/api/local/chat", request, true); code != 409 || calls != 1 {
		t.Fatal(code, calls)
	}
	request["request_id"] = "pause-again"
	if code, _ := f.request("POST", "/api/local/chat", request, true); code != 409 || calls != 1 {
		t.Fatal(code, calls)
	}
	if code, _ := f.request("POST", "/api/local/project-tools/comfyui/action", map[string]any{"app_id": "bilibili", "request_id": "pause-creation", "action": "run"}, true); code != 409 {
		t.Fatal(code)
	}
	code, history := f.request("GET", "/api/local/chat?app_id=bilibili", nil, false)
	raw, _ := json.Marshal(history)
	if code != 200 || strings.Contains(string(raw), "stale-reply") {
		t.Fatal(code, string(raw))
	}
	if value, err := roles.View("bilibili"); err != nil || value.Persona != saved.Persona {
		t.Fatal("role lost", err)
	}
}

func TestApplicationAccessCreatorScope(t *testing.T) {
	f, _, _ := syntheticNoticeFixture(t, true, biliapp.New(t.TempDir()).Registration())
	store, in, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	in.Thread = companion.LocalCreatorThread(in.Sender, "bilibili")
	in.TraceID, in.Text = "creator-tools", "合成测试"
	in.OriginalText = &in.Text
	in.Source = &companion.SourceRef{MessageID: in.TraceID}
	in.MessageTime = time.Now().UTC().Format(time.RFC3339Nano)
	if err = store.Observe(in, localConversationConfig(""), time.Now()); err != nil {
		t.Fatal(err)
	}
	tools := f.handler.chat.tools(store, in)
	tools.run, err = store.OpenLocalToolRun(t.Context(), in, true)
	if err != nil {
		t.Fatal(err)
	}
	checkAppTools(t, tools)
	if tools.catalog["count"] != 1 || tools.catalog["items"].([]map[string]any)[0]["id"] != "bilibili" {
		t.Fatal(tools.catalog)
	}
	for name, input := range map[string]string{
		localAppObservationToolName: `{"action":"persona","app_id":"douyin"}`,
		localInboxToolName:          `{"action":"status","app_id":"douyin"}`,
		localInteractionToolName:    `{"action":"list","app_id":"douyin"}`,
		localPublicationToolName:    `{"action":"list","app_id":"douyin"}`,
		localStationOverviewTool:    `{"scope":"apps","app_id":"douyin"}`,
	} {
		if result, err := tools.Call(t.Context(), name, json.RawMessage(input)); err == nil || result != "" {
			t.Fatalf("cross-scope %s %s", name, result)
		}
	}
}
