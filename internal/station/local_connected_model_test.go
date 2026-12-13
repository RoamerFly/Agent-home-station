package station

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/websession"
)

const connectedTestKey = "synthetic-connected-credential"

func TestConnectedModelLegacyWechatHTTP(t *testing.T) {
	f := localChatFixture(t)
	if err := os.WriteFile(filepath.Join(f.dir, localAppPersonasFile), []byte(`{"version":1,"apps":{"wechat":{"revision":1,"persona":"legacy"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	const path = "/api/local/apps/wechat/persona"
	if status, row := f.request("GET", path, nil, false); status != 200 || row["include_workstation"] != true {
		t.Fatal(status, row)
	}
	for i, change := range []map[string]any{
		{"revision": 1, "persona": "first"},
		{"revision": 2, "persona": "second", "include_workstation": false},
		{"revision": 3, "persona": "third"},
	} {
		if status, row := f.request("PUT", path, change, true); status != 200 || row["include_workstation"] != (i == 0) {
			t.Fatal(status, row)
		}
	}
	if status, row := f.request("GET", path, nil, false); status != 200 || row["include_workstation"] != false || row["persona"] != "third" {
		t.Fatal(status, row)
	}
}

func TestConnectedModelCreatorView(t *testing.T) {
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	store := f.handler.chat.models
	if err := os.WriteFile(store.personaPath, []byte("main-doc-private"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(LocalModelInput{LocalModelSettings: defaultLocalModelSettings(), APIKey: connectedTestKey}); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"bilibili", "douyin"} {
		path := "/api/local/apps/" + app
		for _, inherit := range []bool{false, true, false} {
			code, profile := f.request("GET", path+"/persona", nil, false)
			if code != 200 {
				t.Fatal(code)
			}
			profile["include_workstation"] = inherit
			profile["persona"] = "local-" + app
			if code, row := f.request("PUT", path+"/persona", profile, true); code != 200 {
				t.Fatal(code, row)
			}
			code, row := f.request("GET", path+"/model", nil, false)
			raw, _ := json.Marshal(row)
			if code != 200 || row["model"] != "deepseek-flash" || row["key_configured"] != true || row["source"] != "workstation" ||
				strings.Contains(string(raw), "main-doc-private") != inherit || strings.Contains(string(raw), connectedTestKey) || row["base_url"] != nil || row["persona"] != nil || row["api_key"] != nil {
				t.Fatal(code, row)
			}
		}
	}
	app := f.handler.chat.home.biliWorkbench.app
	power, err := app.Power()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.SetPower(power.Revision, false); err != nil {
		t.Fatal(err)
	}
	if status, row := f.request("GET", "/api/local/apps/bilibili/model", nil, false); status != 200 || row["profile"] == nil || row["model"] != nil || row["workstation_persona"] != nil {
		t.Fatal(status, row)
	}
	if status, _ := f.request("GET", "/api/local/apps/bilibili/model/balance", nil, false); status != 409 {
		t.Fatal(status)
	}
	if status, _ := f.request("GET", "/api/local/apps/unknown-fixture/model", nil, false); status != 404 {
		t.Fatal(status)
	}
}

func TestConnectedModelWechatCallsAndInFlightRevocation(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "applications"), 0700); err != nil {
		t.Fatal(err)
	}
	store := newLocalModelStore(dir)
	if filepath.Dir(store.path) != filepath.Join(dir, "main_setting", "authority") {
		t.Fatal(store.path)
	}
	store.personaPath = sharedPersonaDocumentPath(dir)
	for _, p := range []string{store.path, store.personaPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	main := strings.Repeat("主", 6000) + "END-OF-MAIN"
	if err := os.WriteFile(store.personaPath, []byte(main), 0600); err != nil {
		t.Fatal(err)
	}
	profiles := localAppPersonaStore{dir: dir}
	profile, err := profiles.Save("wechat", localAppPersona{Persona: "wx-only", IncludeWorkstation: true})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var body struct {
			Messages []map[string]string `json:"messages"`
		}
		if r.Header.Get("Authorization") != "Bearer "+connectedTestKey || !strings.HasSuffix(r.URL.Path, "/chat/completions") || json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) == 0 {
			t.Error("unexpected model request")
			w.WriteHeader(400)
			return
		}
		policy := body.Messages[0]["content"]
		if !strings.Contains(policy, "wx-only") || strings.Contains(policy, "END-OF-MAIN") != (n <= 2) || strings.Contains(policy, connectedTestKey) {
			t.Errorf("incorrect role for call %d", n)
		}
		switch n {
		case 2:
			if err := os.WriteFile(store.personaPath, []byte("changed"), 0600); err != nil {
				t.Error(err)
			}
		case 4:
			p, err := profiles.View("wechat")
			if err != nil {
				t.Error(err)
			}
			p.Persona = "wx-only-edited"
			if _, err := profiles.Save("wechat", p); err != nil {
				t.Error(err)
			}
		case 5:
			view, err := store.View()
			if err != nil {
				t.Error(err)
			}
			if _, err := store.Save(LocalModelInput{LocalModelSettings: view, APIKey: "synthetic-replacement-credential"}); err != nil {
				t.Error(err)
			}
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"synthetic-response"}}]}`)
	}))
	defer srv.Close()
	settings := defaultLocalModelSettings()
	settings.Provider, settings.BaseURL = "openai-compatible", srv.URL
	if _, err = store.Save(LocalModelInput{LocalModelSettings: settings, APIKey: connectedTestKey}); err != nil {
		t.Fatal(err)
	}
	m := localApplicationModel{store: store, app: "wechat"}
	history := []map[string]string{{"role": "user", "content": "test"}}
	denied := errors.New("synthetic owner revoked")
	ctx := deepseek.WithRequestGuard(t.Context(), func(context.Context) error { return denied })
	if _, err := m.Chat(ctx, "test", history); !errors.Is(err, denied) || calls.Load() != 0 {
		t.Fatal("host guard replaced", err)
	}
	for i := 1; i <= 5; i++ {
		if i == 3 {
			profile.IncludeWorkstation = false
			if _, err := profiles.Save("wechat", profile); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(store.personaPath); err != nil {
				t.Fatal(err)
			}
		}
		var answer string
		if i == 3 || i == 4 {
			answer, err = m.ChatFunctions(t.Context(), "test", history, nil)
		} else {
			answer, err = m.Chat(t.Context(), "test", history)
		}
		if i == 1 || i == 3 {
			if err != nil || !strings.Contains(answer, "synthetic-response") {
				t.Fatal(i, answer, err)
			}
		} else if answer != "" || !errors.Is(err, errModelScopeChanged) {
			t.Fatal(i, answer, err)
		}
	}
	if calls.Load() != 5 {
		t.Fatal(calls.Load())
	}
}

func TestConnectedModelMetadataChange(t *testing.T) {
	f := localChatFixture(t)
	store := f.handler.chat.models
	if err := os.Remove(store.personaPath); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+connectedTestKey || !strings.HasSuffix(r.URL.Path, "/models") {
			t.Error("unexpected catalogue request")
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"data":[{"id":"catalogue-item"}]}`)
		case 2:
			fmt.Fprintf(w, `{"data":[{"id":"model-%s"}]}`, connectedTestKey)
		case 3:
			view, err := store.View()
			if err != nil {
				t.Error(err)
			}
			if _, err := store.Save(LocalModelInput{LocalModelSettings: view, ClearKey: true}); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"data":[{"id":"stale-item"}]}`)
		}
	}))
	defer srv.Close()
	settings := defaultLocalModelSettings()
	settings.Provider, settings.BaseURL = "openai-compatible", srv.URL
	if _, err := store.Save(LocalModelInput{LocalModelSettings: settings, APIKey: connectedTestKey}); err != nil {
		t.Fatal(err)
	}
	for i, status := range []int{200, 200, 409} {
		code, row := f.request("GET", "/api/local/model/models", nil, false)
		raw, _ := json.Marshal(row)
		if code != status || strings.Contains(string(raw), connectedTestKey) || strings.Contains(string(raw), "stale-item") || strings.Contains(string(raw), "catalogue-item") != (i == 0) || i == 1 && row["warning"] == nil {
			t.Fatal(code, row)
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}

func TestConnectedModelBalanceDropsStaleResult(t *testing.T) {
	f := localChatFixture(t)
	h := f.handler.chat
	saved, err := h.models.Save(LocalModelInput{LocalModelSettings: defaultLocalModelSettings(), APIKey: connectedTestKey})
	if err != nil {
		t.Fatal(err)
	}
	const origin = "http://127.0.0.1"
	owner, err := websession.New("synthetic-owner-password", origin, "balance")
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", origin+"/api/local/model/balance", nil)
	login := httptest.NewRecorder()
	if !owner.AutoLogin(login, r) {
		t.Fatal("login")
	}
	r.AddCookie(login.Result().Cookies()[0])
	r.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	called := false
	h.modelBalance(owner, func(_ *deepseek.Client, ctx context.Context) (deepseek.Balance, error) {
		called = true
		if _, err := h.models.Save(LocalModelInput{LocalModelSettings: saved, ClearKey: true}); err != nil {
			t.Fatal(err)
		}
		return deepseek.Balance{Infos: []deepseek.BalanceInfo{{Total: "912.34"}}}, nil
	})(w, r)
	if !called || w.Code != 409 || strings.Contains(w.Body.String(), "912.34") {
		t.Fatal(called, w.Code, w.Body)
	}
}

func TestConnectedModelCreatorDropsLateDraft(t *testing.T) {
	f := localChatFixture(t)
	calls := 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(context.Context, string, []map[string]string) (string, error) {
			calls++
			store := localAppPersonaStore{dir: f.dir}
			profile, err := store.View("bilibili")
			if err != nil {
				t.Fatal(err)
			}
			profile.Persona = "updated"
			if _, err := store.Save("bilibili", profile); err != nil {
				t.Fatal(err)
			}
			return `{"items":[{"id":"123","text":"late"}]}`, nil
		}), nil
	}
	drafts, err := generateCreatorReplies(t.Context(), f.handler.chat, creatorPlatformAccount{App: "bilibili"}, creatorWorkContext{Title: "test", Recognition: "test"}, []creatorReplyTarget{{ID: "123", Text: "test"}}, false)
	if len(drafts) != 0 || !errors.Is(err, errModelScopeChanged) || calls != 1 {
		t.Fatal(drafts, err, calls)
	}
}

func TestConnectedModelMainChatDropsLateResult(t *testing.T) {
	f := localChatFixture(t)
	h := f.handler.chat
	var calls atomic.Int32
	h.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(context.Context, string, []map[string]string) (string, error) {
			calls.Add(1)
			if _, err := h.models.Save(LocalModelInput{LocalModelSettings: defaultLocalModelSettings(), APIKey: connectedTestKey}); err != nil {
				t.Error(err)
			}
			return `{"action":"reply","messages":["synthetic-late-answer"],"reason":"reply"}`, nil
		}), nil
	}
	code, row := localChatSend(f, "model-replaced", "test")
	data, _ := json.Marshal(row)
	if calls.Load() != 1 || code == 200 || strings.Contains(string(data), "synthetic-late-answer") {
		t.Fatal(calls.Load(), code, row)
	}
}

func TestConnectedModelNeutralAnalysisRechecksModelAndAccount(t *testing.T) {
	store := newLocalModelStore(t.TempDir())
	store.personaPath = filepath.Join(t.TempDir(), "unavailable")
	settings := defaultLocalModelSettings()
	revoked := errors.New("synthetic account revoked")
	for _, changeModel := range []bool{false, true} {
		active := true
		model := localModelFunc(func(context.Context, string, []map[string]string) (string, error) {
			if changeModel {
				if _, err := store.Save(LocalModelInput{LocalModelSettings: settings, APIKey: connectedTestKey}); err != nil {
					t.Fatal(err)
				}
			} else {
				active = false
			}
			return "late", nil
		})
		result, err := store.neutralCreatorChat(t.Context(), model, settings, "analysis", "work", func() error {
			if !active {
				return revoked
			}
			return nil
		})
		want := revoked
		if changeModel {
			want = errModelScopeChanged
		}
		if result != "" || !errors.Is(err, want) {
			t.Fatal(changeModel, result, err)
		}
	}
}

func TestConnectedModelCreatorLegacyAndBlank(t *testing.T) {
	s := localAppPersonaStore{dir: t.TempDir()}
	legacy := `{"version":1,"apps":{"douyin":{"revision":7,"persona":"local","include_workstation":false},"bilibili":{"revision":4,"persona":"local","include_workstation":true}}}`
	if err := os.WriteFile(filepath.Join(s.dir, localAppPersonasFile), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"douyin", "bilibili"} {
		p, err := s.View(app)
		if err != nil || p.IncludeWorkstation != (app == "bilibili") {
			t.Fatal(app, p, err)
		}
		p.Persona, p.IncludeWorkstation = "", false
		if _, err := s.Save(app, p); err != nil {
			t.Fatal(err)
		}
		p, err = s.View(app)
		if err != nil || p.Persona != "" || p.IncludeWorkstation {
			t.Fatal(app, p, err)
		}
	}
}
