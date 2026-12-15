package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
)

type summaryTestBridge struct{ testDesktopBridge }

func (b summaryTestBridge) verify(_ context.Context, _ string, a DesktopAI) error {
	if a.Source != "station" || a.Grant != "test-grant" {
		return errStationChanged
	}
	return nil
}
func (b summaryTestBridge) reply(_ context.Context, _ string, a DesktopAI, _ string, messages []map[string]string) (string, error) {
	if a.Source != "station" || len(messages) != 1 || !strings.Contains(messages[0]["content"], "station-only") || strings.Contains(messages[0]["content"], "independent-only") {
		return "", errStationChanged
	}
	if strings.Contains(messages[0]["content"], `"existing_candidates"`) {
		return `{"entries":[],"commitments":[]}`, nil
	}
	var payload struct {
		Items []struct {
			ID string `json:"source_event_id"`
		} `json:"new_chronological_messages"`
	}
	if json.Unmarshal([]byte(messages[0]["content"]), &payload) != nil || len(payload.Items) == 0 || payload.Items[0].ID == "" {
		return "", errStationChanged
	}
	return fmt.Sprintf(`{"version":1,"people":[],"topics":[{"text":"station-summary","state":"active","at":"","source_event_ids":[%q]}],"current_focus":"","media":[],"pending_tasks":[],"preferences":[],"corrections":[]}`, payload.Items[0].ID), nil
}
func TestDesktopRoleMemoryFollowsWorker(t *testing.T) {
	f := setup(t)
	f.login()
	m := f.manager
	m.bridge = summaryTestBridge{testDesktopBridge{windowsBridge{t.TempDir()}}}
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
	for i := 0; i < c.ContextConfig().RecentMessages+2; i++ {
		observe(store, fmt.Sprintf("station-only-%d", i))
	}
	id := list(1)
	if id == before {
		t.Fatal("stale scope usable")
	}
	path := "companion/memory/" + id
	request("POST", "companion/memory/"+before+"/clear", map[string]any{}, 409)
	request("POST", path+"/notes", map[string]string{"text": "station-note"}, 200)
	request("GET", "memory/"+id, nil, 200)
	rebuild := "memory/" + id + "/rebuild"
	local, _, _ := strings.Cut(id, ".")
	if err := store.QueueRebuild(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	progress := func() companion.RebuildProgress {
		var v companion.RebuildProgress
		if err := json.Unmarshal(request("GET", rebuild, nil, 200), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	first := progress()
	if first.Request == "" || first.Running || first.Paused {
		t.Fatal(first)
	}
	control := func(action, key string, want int) {
		request("POST", rebuild+"/control", map[string]string{"action": action, "request": key}, want)
	}
	control("pause", first.Request, 200)
	if ids, e := store.PendingRebuilds(t.Context()); e != nil || len(ids) != 0 {
		t.Fatal(ids, e)
	}
	release()
	release = nil
	paused := progress()
	if !paused.Paused || paused.Request == first.Request {
		t.Fatal(paused)
	}
	control("resume", first.Request, 409)
	request("POST", rebuild, map[string]any{}, 409)
	store, release, err = m.acquireStationMemory(m.currentWorkerStateDir())
	if err != nil {
		t.Fatal(err)
	}
	control("resume", paused.Request, 200)
	m.memoryRunnerWG.Wait()
	if v := progress(); v.Request != "" || v.Running {
		t.Fatal(v)
	}
	control("resume", paused.Request, 409)
	request("POST", rebuild, map[string]any{}, 202)
	m.memoryRunnerWG.Wait()
	if pending, e := store.PendingRebuilds(context.Background()); e != nil || len(pending) != 0 {
		t.Fatal("station rebuild pending", pending, e)
	}
	release()
	release = nil
	data := request("GET", path, nil, 200)
	if !bytes.Contains(data, []byte("station-only")) || !bytes.Contains(data, []byte("station-note")) || bytes.Contains(data, []byte("independent-only")) {
		t.Fatal("wrong store after reopen", string(data))
	}
	request("POST", path+"/compress", map[string]any{}, 202)
	m.compressionWG.Wait()
	status := request("GET", path+"/compression", nil, 200)
	if !bytes.Contains(status, []byte(`"changed":true`)) {
		t.Fatalf("summary not saved: %s", status)
	}
	data = request("GET", path, nil, 200)
	if !bytes.Contains(data, []byte("station-summary")) || !bytes.Contains(request("GET", path+"/history?offset=0", nil, 200), []byte("station-only")) {
		t.Fatalf("wrong station summary: %.500s", data)
	}
	request("POST", path+"/clear", map[string]any{}, 200)
	change("independent")
	request("POST", path+"/compress", map[string]any{}, 409)
	request("GET", path+"/compression", nil, 409)
	request("POST", "memory/"+id+"/rebuild", map[string]any{}, 409)
	request("GET", rebuild, nil, 409)
	control("pause", first.Request, 409)
	if status := request("GET", "companion/memory/"+list(1)+"/compression", nil, 200); !bytes.Contains(status, []byte(`"idle"`)) {
		t.Fatalf("old job exposed: %s", status)
	}
	request("POST", path+"/clear", map[string]any{}, 409)
	data = request("GET", "companion/memory/"+list(1), nil, 200)
	if !bytes.Contains(data, []byte("independent-only")) || bytes.Contains(data, []byte("station-")) {
		t.Fatal("independent store changed", string(data))
	}
}
