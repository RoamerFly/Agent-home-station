package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStationSpeechCatalogAndRequestScope(t *testing.T) {
	f, p := trustedAgent(t)
	f.manager.mu.Lock()
	f.manager.config.Companion.Permissions.SendVoice = true
	f.manager.mu.Unlock()
	var posts atomic.Int32
	var legacy atomic.Bool
	stamp := strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session":
			http.SetCookie(w, &http.Cookie{Name: "synthetic", Value: "fixture"})
			_, _ = w.Write([]byte(`{"authenticated":true,"csrf":"fixture"}`))
		case stationSpeechRoute:
			if r.Method == http.MethodGet {
				current := stamp
				if legacy.Load() {
					current = ""
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"voices": []stationSpeechVoice{{ID: "fixture", Version: "voice-v1", SpeedMin: 0.5, SpeedMax: 1.5}}, "authorization": current})
				return
			}
			var fields map[string]any
			if json.NewDecoder(r.Body).Decode(&fields) != nil || fields["authorization"] != stamp || fields["voice_id"] != "fixture" || len(fields) != 5 {
				t.Error("incorrect workstation request")
			}
			posts.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"authorization": strings.Repeat("b", 64), "voice_id": "fixture", "voice_version": "voice-v1", "wav_base64": "YQ=="})
		default:
			t.Error("unexpected workstation request")
		}
	}))
	defer server.Close()
	t.Setenv("AGENT_STATION_URL", server.URL)
	ctx := t.Context()
	catalog, err := p.stationSpeechCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := p.ListSpokenReply(ctx)
	if err != nil || len(tools) != 2 || tools[0].Name != "station_speech_voices" || tools[1].Name != "speech_synthesize" || !p.enabled("station_speech_voices") || !p.enabled("speech_synthesize") {
		t.Fatal("station-only speech not granted", err, len(tools))
	}
	visible, err := p.callSpeech(ctx, "station_speech_voices", json.RawMessage(`{}`))
	if err != nil || !strings.Contains(visible, "fixture") || strings.Contains(visible, stamp) || strings.Contains(visible, catalog.scope) {
		t.Fatal("scope proof leaked", err)
	}
	args := json.RawMessage(`{"voice_id":"fixture","text":"synthetic"}`)
	original := p.trace
	for _, change := range []string{"account", "thread", "sender", "trace", "task"} {
		p.trace = original
		switch change {
		case "account":
			p.trace.Account = "another"
		case "thread":
			p.trace.Thread = "another"
		case "sender":
			p.trace.Sender = "another"
		case "trace":
			p.trace.TraceID = "another"
		case "task":
			p.trace.TaskID = "not-a-task"
		}
		if got, err := p.synthesizeStationSpeech(ctx, args, catalog); err == nil || got != "" || posts.Load() != 0 {
			t.Fatal("foreign speech submitted", change)
		}
	}
	p.trace = original
	if got, err := p.synthesizeStationSpeech(ctx, args, catalog); err == nil || got != "" || posts.Load() != 1 || !strings.Contains(err.Error(), "所选声线") {
		t.Fatal("mismatched speech receipt", err)
	}
	legacy.Store(true)
	if _, err := p.stationSpeechCatalog(ctx); err == nil {
		t.Fatal("legacy catalog accepted without authorization")
	}
}
