package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDynamicDraftScope(t *testing.T) {
	target := Target{Scope: "account", Account: "101", Work: "dynamic-9007199254740993", ID: "102"}
	if !target.validDraft() || target.valid() {
		t.Fatal("dynamic draft must not enter video review or delivery")
	}
	video := target
	video.Work = "BV1DEMO00001"
	if target.digest() == video.digest() {
		t.Fatal("video draft collision")
	}
	target.Scope, target.Account = "offline", ""
	if target.validDraft() {
		t.Fatal("dynamic account required")
	}
}

func TestPrivateSettingsAndDrafts(t *testing.T) {
	base := t.TempDir()
	s := New(base, "bilibili")
	mux := http.NewServeMux()
	s.Register(mux)
	call := func(path string, params any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(params)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/"+path, bytes.NewReader(b)))
		if w.Code != want || strings.Contains(w.Body.String(), "synthetic-offline-value") {
			t.Fatalf("%s status %d", path, w.Code)
		}
		return w.Body.Bytes()
	}
	v := settings{Options: Options{Source: "independent", Provider: "compatible", Base: "https://example.invalid/v1", Model: "sample", Thinking: "off", Role: "测试角色"}, Key: "synthetic-offline-value"}
	v.Inherit = true
	call("settings/save", v, 400)
	v.Inherit = false
	var initial view
	if json.Unmarshal(call("settings/save", v, 200), &initial) != nil || !initial.Ready || !initial.HasKey || initial.Inherit {
		t.Fatal("invalid public view")
	}
	call("settings/save", v, 409)
	v.Revision = initial.Revision
	v.Key = ""
	v.Base = "https://different.invalid"
	call("settings/save", v, 400)
	v.Base = "https://user:pass@example.invalid/"
	v.Key = "synthetic-offline-value"
	call("settings/save", v, 400)
	call("generate", map[string]any{"inherit": true}, 400)
	current, e := s.read()
	if e != nil || current.Revision != initial.Revision {
		t.Fatal(e)
	}
	target := Target{Scope: "offline", Work: "BV1GJ411x7h7", ID: "30"}
	saved, e := s.draft(target, &Draft{Text: "未发布的草稿"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.draft(target, &Draft{Text: "stale"}); e != errConflict {
		t.Fatal(e)
	}
	again, e := New(base, "bilibili").draft(target, nil)
	if e != nil || again != saved {
		t.Fatal(e)
	}
	target.ID = "31"
	empty, e := s.draft(target, nil)
	if e != nil || empty.Text != "" {
		t.Fatal("cross comment")
	}
	other, e := New(base, "douyin").read()
	if e != nil || other.Key != "" || other.Revision != "" {
		t.Fatal("cross app")
	}
	paths, _ := filepath.Glob(filepath.Join(s.dir, "*.bin"))
	if len(paths) != 3 { // settings, draft and its encrypted target index
		t.Fatal("missing encrypted records")
	}
	for _, p := range paths {
		raw, e := os.ReadFile(p)
		if e != nil || bytes.Contains(raw, []byte("synthetic-offline-value")) || bytes.Contains(raw, []byte(saved.Text)) || bytes.Contains(raw, []byte(target.Work)) || bytes.Contains(raw, []byte("测试角色")) {
			t.Fatal("unprotected record")
		}
	}
	call("settings/forget", map[string]string{"revision": initial.Revision}, 200)
	current, e = s.read()
	if e != nil || current.Key != "" || current.public().Ready {
		t.Fatal("key retained")
	}
}

func TestModelRevisionRejectsLateReply(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected credential")
		}
		close(started)
		<-release
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"旧结果"},"finish_reason":"stop"}]}`))
	}))
	defer local.Close()
	s := New(t.TempDir(), "bilibili")
	v, e := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Base: local.URL, Model: "local", Thinking: "off"}}, false)
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.generate(context.Background(), generateRequest{Revision: v.Revision, Comment: prompt{Message: "测试"}})
		done <- err
	}()
	select {
	case <-started:
	case e := <-done:
		t.Fatal(e)
	}
	changed := v
	changed.Role = "新的工作台人设"
	_, e = s.configure(changed, false)
	close(release)
	if e != nil {
		t.Fatal(e)
	}
	if err := <-done; err != errChanged {
		t.Fatal("old result accepted", err)
	}
}
