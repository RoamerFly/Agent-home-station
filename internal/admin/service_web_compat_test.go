package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/pluginruntime"
)

func TestWebServiceCapabilityMapsAudioAliasToInstalledSearch(t *testing.T) {
	if got := webServiceCapability("web_audio_search"); got != "web.search" {
		t.Fatalf("audio alias capability=%q", got)
	}
	if got := webServiceCapability("web_fetch"); got != "web.read" {
		t.Fatalf("fetch capability=%q", got)
	}
}

func TestWebSearchCatalogBinding(t *testing.T) {
	args := json.RawMessage(`{"query":"Canvas  tote-bags","source":"alibaba"}`)
	job := pluginhost.Job{Tool: "web.search", Arguments: args}
	policy := servicePluginPolicy{}
	url := "https://www.alibaba.com/wholesale/canvas-tote-bags.html"
	if err := policy.validatePublicWebRead(t.Context(), job, url, 2<<20, 6); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{url + "?next=other", url + "/../private", strings.Replace(url, "tote", "other", 1), "https://login.alibaba.com/"} {
		if policy.validatePublicWebRead(t.Context(), job, bad, 2<<20, 6) == nil {
			t.Fatal("unbound url", bad)
		}
	}
	check := true
	item := serviceWebItem{Title: "Canvas Tote Bags", URL: "https://www.alibaba.com/product-detail/Synthetic_12345678.html"}
	r := serviceWebResult{Source: url, Backend: "public", MatchQuality: "partial_title_match", CandidateCheck: &check, Items: []serviceWebItem{item}}
	validate := func() error { return validateCatalogResults("Canvas tote bags", r, map[string]bool{url: true}) }
	if validate() != nil || validateCatalogResults("Canvas tote bags", r, nil) == nil {
		t.Fatal("catalog source verification")
	}
	r.MatchQuality = "exact"
	if validate() == nil {
		t.Fatal("accepted unverified exact match")
	}
	r.MatchQuality = "partial_title_match"
	r.Items[0].URL = "https://example.test/product-detail/Synthetic_12345678.html"
	if validate() == nil {
		t.Fatal("accepted foreign item")
	}
}

func TestWebSearchAllowsOnlyDeclaredThirdPublicIndex(t *testing.T) {
	_, p := trustedAgent(t)
	args := json.RawMessage(`{"query":"歌手 歌名","source":"bilibili"}`)
	policy := servicePluginPolicy{p: p}
	job := pluginhost.Job{Tool: "web.search", Arguments: args}
	allowed := "https://search.brave.com/search?q=%E6%AD%8C%E6%89%8B+%E6%AD%8C%E5%90%8D+site%3Abilibili.com%2Fvideo"
	if err := policy.validatePublicWebRead(t.Context(), job, allowed, 2<<20, 6); err != nil {
		t.Fatal("declared fallback index rejected", err)
	}
	if err := policy.validatePublicWebRead(t.Context(), job, "https://search.brave.com/search?q=changed", 2<<20, 6); err == nil {
		t.Fatal("changed fallback query accepted")
	}
	if err := policy.validatePublicWebRead(t.Context(), job, "https://example.test/search?q=anything", 2<<20, 6); err == nil {
		t.Fatal("unlisted public index accepted")
	}
	if err := policy.validatePublicWebRead(t.Context(), job, allowed, 2<<20, 20); err == nil {
		t.Fatal("unrequested public search timeout accepted")
	}
}

func TestConfiguredDeepSeekMayUseBoundPublicSearchFallback(t *testing.T) {
	f, p := trustedAgent(t)
	store, installed := installPublicWebFixture(t, f)
	var err error
	installed, err = store.SetEnabled(t.Context(), installed.Package.ID, installed.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.SaveConfiguration(t.Context(), installed.Package.ID, pluginhost.ConfigUpdate{
		Values:  map[string]json.RawMessage{"search_backend": json.RawMessage(`"deepseek"`)},
		Secrets: map[string]string{"search_key": "synthetic-search-key"},
	})
	if err != nil {
		t.Fatal(err)
	}
	installed, err = store.SetEnabled(t.Context(), installed.Package.ID, installed.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	policy := servicePluginPolicy{p: p}
	job := pluginhost.Job{ID: "fallback-1", Plugin: "web-search", Tool: "web.search", Arguments: json.RawMessage(`{"query":"测试 搜索"}`)}
	allowed := "https://www.bing.com/search?q=%E6%B5%8B%E8%AF%95+%E6%90%9C%E7%B4%A2&format=rss"
	if err := policy.validatePublicWebRead(t.Context(), job, allowed, 2<<20, 6); err == nil {
		t.Fatal("fallback bypassed primary")
	}
	policy.deepseek = map[string]deepSeekSearchEvidence{job.ID: {failedArgs: namedSpeechSHA(job.Arguments)}}
	if err := policy.validatePublicWebRead(t.Context(), job, allowed, 2<<20, 6); err != nil {
		t.Fatalf("bound public fallback rejected: %v", err)
	}
	if err := policy.validatePublicWebRead(t.Context(), job, "https://www.bing.com/search?q=changed&format=rss", 2<<20, 6); err == nil {
		t.Fatal("changed fallback query accepted")
	}
}

func TestWebSearchRespectsExplicitPublicTimeout(t *testing.T) {
	f, p := trustedAgent(t)
	_, installed := installPublicWebFixture(t, f)
	policy := servicePluginPolicy{p: p}
	job := pluginhost.Job{Plugin: installed.Package.ID, Tool: "web.search", Arguments: json.RawMessage(`{"query":"测试 搜索","timeout_seconds":20}`)}
	url := "https://www.bing.com/search?q=%E6%B5%8B%E8%AF%95+%E6%90%9C%E7%B4%A2&format=rss"
	if err := policy.validatePublicWebRead(t.Context(), job, url, 2<<20, 20); err != nil {
		t.Fatalf("explicit timeout rejected: %v", err)
	}
}

func installPublicWebFixture(t *testing.T, f *webFixture) (*pluginhost.Store, pluginhost.InstalledPackage) {
	t.Helper()
	s, err := f.manager.packageStore()
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Prepare(t.Context(), "../../plugins/web-search")
	if err != nil {
		t.Fatal(err)
	}
	i, err := s.Install(t.Context(), p.Token, p.Digest, []string{"network"})
	if err != nil {
		t.Fatal(err)
	}
	i, err = s.SetEnabled(t.Context(), i.Package.ID, i.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := pluginruntime.NewController(s, &packageTestExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	f.manager.packageRuntime, f.manager.packageRuntimeReady = runtime, true
	return s, i
}

func TestWebPluginAliasesRequireExplicitMigrationForEveryOldBackend(t *testing.T) {
	for _, backend := range []string{"public", "deepseek", "openai-compatible"} {
		t.Run(backend, func(t *testing.T) {
			f, p := trustedAgent(t)
			f.manager.config.Provider = backend
			f.manager.config.APIKey = "synthetic-old-model-key"
			// A nil Hub makes any accidental built-in dispatch fail immediately.
			p.hub = nil
			for _, name := range []string{"web_search", "web_audio_search", "web_fetch", "web_discover"} {
				_, err := p.Call(t.Context(), name, json.RawMessage(`{"query":"synthetic","url":"https://must-not-resolve.invalid/"}`))
				var web *mcptools.WebError
				if !errors.As(err, &web) || web.Code != "web_plugin_migration_required" || p.enabled(name) {
					t.Fatal("uninstalled public tool reached legacy backend", name, err)
				}
				if description := mcptools.FailureDescription(err); !strings.Contains(description, "web_plugin_migration_required") || strings.Contains(description, "synthetic-old-model-key") {
					t.Fatal("migration requirement hidden or leaked legacy credentials", description)
				}
			}
		})
	}
}

func TestWebPluginAliasesDoNotFallBackWhenDisabledRemovedOrMisconfigured(t *testing.T) {
	for _, state := range []string{"disabled", "removed", "misconfigured", "runtime_unavailable"} {
		t.Run(state, func(t *testing.T) {
			f, p := trustedAgent(t)
			s, i := installPublicWebFixture(t, f)
			p.hub = nil
			executor := &packageTestExecutor{}
			runtime, err := pluginruntime.NewController(s, executor)
			if err != nil {
				t.Fatal(err)
			}
			f.manager.packageRuntime, f.manager.packageRuntimeReady = runtime, state != "runtime_unavailable"
			switch state {
			case "disabled", "removed", "misconfigured":
				i, err = s.SetEnabled(t.Context(), i.Package.ID, i.Revision, false)
				if err != nil {
					t.Fatal(err)
				}
				if state == "removed" {
					db, openErr := sql.Open("sqlite", filepath.Join(f.dir, "plugin-host", "plugins.sqlite"))
					if openErr != nil {
						t.Fatal(openErr)
					}
					_, err = db.ExecContext(t.Context(), `UPDATE installed SET removed=1 WHERE id=?`, i.Package.ID)
					db.Close()
				} else if state == "misconfigured" {
					_, err = s.SaveConfiguration(t.Context(), i.Package.ID, pluginhost.ConfigUpdate{Values: map[string]json.RawMessage{"search_backend": json.RawMessage(`"deepseek"`)}})
					if err == nil {
						i, err = s.SetEnabled(t.Context(), i.Package.ID, i.Revision, true)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"web_search", "web_audio_search"} {
				if result, err := p.Call(context.Background(), name, json.RawMessage(`{"query":"synthetic"}`)); err == nil || result != "" {
					t.Fatal("unavailable plugin fell through", state, name, result, err)
				}
			}
			if executor.calls != 0 {
				t.Fatal("unavailable plugin executed", state, executor.calls)
			}
		})
	}
}
