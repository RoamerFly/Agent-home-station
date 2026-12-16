package admin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/companion"
)

func TestStationComfyNoImplicitExecutableMount(t *testing.T) {
	f, accounts := managedAccountPair(t)
	p := accounts[1]
	for _, sub := range []string{"workflows", "custom_nodes"} {
		dir := filepath.Join(f.dir, "resources", "comfyui", sub)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, request := range []string{`{}`, `{"global":true}`} {
			cfg, err := p.scopedHostConfig(json.RawMessage(request))
			if err != nil {
				t.Fatal(err)
			}
			for _, root := range append(cfg.Roots, cfg.Isolation.ReadOnly...) {
				if pathWithin(root, dir) {
					t.Fatalf("unexpected mount %s", root)
				}
			}
		}
	}
}

func TestStationComfyResourceScope(t *testing.T) {
	f, accounts := managedAccountPair(t)
	p := accounts[0]
	fishManage(t, f, "test", "bind_fish", 200)
	// The owner in an authorized group is still in a group.
	for _, sender := range []string{"wxid_owner", "member"} {
		trace := p.trace
		trace.Sender = sender
		p.SetTrace(trace)
		for _, raw := range []string{`{"action":"files","arguments":{"action":"list"}}`, `{"action":"models"}`, `{"action":"register","arguments":{}}`, `{"action":"author","goal":"draft"}`} {
			if _, err := p.callStationComfy(t.Context(), json.RawMessage(raw)); err == nil || err.Error() != "station_comfy_resource_denied" {
				t.Fatalf("%s %s: %v", sender, raw, err)
			}
		}
		for _, action := range []string{"run", "workflows"} {
			if key, ok := p.comfyResourceAuthority(action, nil); !ok || key != "shared" {
				t.Fatal(action, key, ok)
			}
		}
	}
	p.SetTrace(companion.Input{Channel: "wechat", Account: p.manager.native.Account(), Thread: "wxid_owner", Sender: "wxid_owner", TraceID: "test-comfy", Mode: "direct"})
	write := json.RawMessage(`{"action":"write"}`)
	key, ok := p.comfyResourceAuthority("files", write)
	if !ok || key == "" || key == "shared" {
		t.Fatal("bound owner missing")
	}
	cfg := p.manager.agent.config()
	cfg.Host.Mode = "read"
	if err := p.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []json.RawMessage{write, json.RawMessage(`{"action":"read","Action":"write"}`), json.RawMessage(`{"action":"write","action":"list"}`)} {
		if _, ok := p.comfyResourceAuthority("files", raw); ok {
			t.Fatal(string(raw))
		}
	}
	for _, op := range []string{"register", "author"} {
		if _, ok := p.comfyResourceAuthority(op, nil); ok {
			t.Fatal(op)
		}
	}
	if next, ok := p.comfyResourceAuthority("files", json.RawMessage(`{"action":"roots"}`)); !ok || next == key {
		t.Fatal(next, ok)
	}
	trace := p.trace
	trace.TaskID = "missing-task"
	p.SetTrace(trace)
	if _, ok := p.comfyResourceAuthority("models", nil); ok {
		t.Fatal("inactive task")
	}
}
