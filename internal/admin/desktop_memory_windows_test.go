package admin

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"wechat-bot/internal/companion"
)

func TestDesktopRoleMemoryFollowsWorker(t *testing.T) {
	f := setup(t)
	f.login()
	m := f.manager
	m.bridge = testDesktopBridge{windowsBridge{t.TempDir()}}
	m.config.AI = &DesktopAI{Source: "independent"}
	c := m.Config().Companion
	c.Permissions.Remember = true
	observe := func(store *companion.Store, text string) {
		t.Helper()
		in := companion.Input{Channel: "wechat", Account: "test", Thread: "filehelper", Text: text, Mode: "direct"}
		if err := store.Observe(in, c, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, path string, body any, want int) []byte {
		t.Helper()
		code, data, _ := f.request(method, "/api/"+path, body, true, true)
		if code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, code, want, data)
		}
		return data
	}
	list := func(n int) string {
		t.Helper()
		var v struct{ Scopes []companion.ScopeSummary }
		data := request("GET", "companion/state", nil, 200)
		if json.Unmarshal(data, &v) != nil || len(v.Scopes) != n {
			t.Fatalf("unexpected scopes: %s", data)
		}
		if n == 0 {
			return ""
		}
		return v.Scopes[0].ID
	}
	change := func(source string) {
		t.Helper()
		cfg := m.Config().Config
		cfg.AI.Source = source
		cfg.Companion.Permissions.Remember = true
		if _, err := m.Save(ConfigInput{Config: cfg}); err != nil {
			t.Fatal(err)
		}
	}
	observe(m.memory, "independent-only")
	before := list(1)
	change("station")
	list(0)
	store, release, err := m.acquireStationMemory(m.currentWorkerStateDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	observe(store, "station-only")
	id := list(1)
	if id == before {
		t.Fatal("stale scope usable")
	}
	path := "companion/memory/" + id
	request("POST", "companion/memory/"+before+"/clear", map[string]any{}, 409)
	request("POST", path+"/notes", map[string]string{"text": "station-note"}, 200)
	request("GET", "memory/"+id, nil, 200)
	request("POST", "memory/"+id+"/rebuild", map[string]any{}, 409)
	release()
	release = nil
	data := request("GET", path, nil, 200)
	if !bytes.Contains(data, []byte("station-only")) || !bytes.Contains(data, []byte("station-note")) || bytes.Contains(data, []byte("independent-only")) {
		t.Fatal("wrong store after reopen", string(data))
	}
	request("POST", path+"/clear", map[string]any{}, 200)
	change("independent")
	request("POST", path+"/clear", map[string]any{}, 409)
	data = request("GET", "companion/memory/"+list(1), nil, 200)
	if !bytes.Contains(data, []byte("independent-only")) || bytes.Contains(data, []byte("station-")) {
		t.Fatal("independent store changed", string(data))
	}
}
