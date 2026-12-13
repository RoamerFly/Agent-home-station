package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wechat-bot/internal/deepseek"
)

func TestSharedStationVisionBindings(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "synthetic")
	t.Setenv("AGENT_STATION_ADMIN_PASSWORD_FILE", marker)
	f, n, initial, ctx := mediaPolicyFixture(t, false)
	if err := os.WriteFile(marker, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	var changed, redirect, revoke atomic.Bool
	var calls, forwarded atomic.Int32
	images := initial.Images()
	original := bytes.Clone(images[0].Data)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session":
			http.SetCookie(w, &http.Cookie{Name: "test", Value: "login"})
			w.Write([]byte(`{"authenticated":true,"csrf":"synthetic"}`))
		case stationVisionPath:
			if r.URL.Query().Get("view") != "application" || r.Header.Get("Cookie") != "test=login" {
				t.Error("binding request")
			}
			if changed.Load() {
				w.Write([]byte(`{"ready":true,"binding":"next"}`))
				return
			}
			w.Write([]byte(`{"ready":true,"binding":"initial"}`))
		case stationVisionPath + "/observe":
			calls.Add(1)
			if redirect.Load() {
				http.Redirect(w, r, "/other", 307)
				return
			}
			var body struct {
				Binding, Source string
				Images          []deepseek.Image
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || !strings.HasPrefix(body.Source, "wechat:") || body.Binding != "initial" || len(body.Images) != 1 || !bytes.Equal(body.Images[0].Data, original) || r.Header.Get("X-CSRF-Token") != "synthetic" {
				t.Error("source changed")
			}
			if revoke.Load() {
				f.manager.mu.Lock()
				f.manager.config.Behavior.ReadImages = false
				f.manager.mu.Unlock()
			}
			w.Write([]byte(`{"text":"synthetic result","binding":"initial"}`))
		default:
			forwarded.Add(1)
			http.Error(w, "unexpected", 400)
		}
	}))
	defer server.Close()
	t.Setenv("AGENT_STATION_URL", server.URL)
	incoming, err := f.manager.newMediaPluginPolicy(ctx, n.msg, "Read", images, 400)
	if err != nil {
		t.Fatal(err)
	}
	images[0].Data[0] ^= 1
	if text, err := incoming.Observe(ctx); err != nil || text != "synthetic result" {
		t.Fatal(text, err)
	}
	if err := incoming.CheckCompleted(ctx); err != nil {
		t.Fatal(err)
	}
	changed.Store(true)
	if incoming.CheckCompleted(ctx) == nil {
		t.Fatal("changed configuration returned completed result")
	}
	changed.Store(false)
	valid := true
	bound, err := f.manager.newBoundMediaVisualObservationPolicy(ctx, []deepseek.Image{{Data: original}}, boundVisualInvocation(), 2, func(context.Context) error {
		if !valid {
			return errors.New("source changed")
		}
		return nil
	}, "Read", 220)
	if err != nil {
		t.Fatal(err)
	}
	valid = false
	if text, err := bound.Observe(ctx); err == nil || text != "" || calls.Load() != 1 {
		t.Fatal("revoked source submitted")
	}
	valid = true
	redirect.Store(true)
	if text, err := bound.Observe(ctx); err == nil || text != "" || forwarded.Load() != 0 {
		t.Fatal("followed redirect")
	}
	redirect.Store(false)
	revoke.Store(true)
	if text, err := incoming.Observe(ctx); err == nil || text != "" || calls.Load() != 3 {
		t.Fatal("late reply", text, err)
	}
}

type voiceAuthorityNative struct {
	*bindingChannelsNative
	reads int
}

func (n *voiceAuthorityNative) IncomingMedia(context.Context, string, int64) ([]byte, string, error) {
	n.reads++
	return syntheticWAV(), "audio/wav", nil
}

func TestIncomingVoiceCacheRequiresCurrentAuthority(t *testing.T) {
	t.Setenv("AGENT_STATION_ADMIN_PASSWORD_FILE", filepath.Join(t.TempDir(), "absent"))
	f, n, p, ctx := transcriptionFixture(t, false)
	native := &voiceAuthorityNative{bindingChannelsNative: n}
	f.manager.native = native
	a := mediaUnderstanding{manager: f.manager}
	access, err := f.manager.receivedVoiceAccess(ctx, n.msg)
	if err != nil {
		t.Fatal(err)
	}
	asset, _, err := a.rememberIncomingOriginal(ctx, n.msg, "voice", 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.manager.saveMessageObservation("voices", agentID(access.scope, asset.Hash), "fixture", "approved transcript"); err != nil {
		t.Fatal(err)
	}
	if text, err := a.recognizeVoice(ctx, n.msg); err != nil || !strings.Contains(text, "approved transcript") || native.reads != 1 {
		t.Fatal(text, err, native.reads)
	}
	item, err := p.store.Installed(ctx, "media-understanding")
	if err != nil {
		t.Fatal(err)
	}
	item, err = p.store.SetEnabled(ctx, item.Package.ID, item.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := a.recognizeVoice(ctx, n.msg); err == nil || text != "" || native.reads != 1 {
		t.Fatal("disabled tool reused transcript")
	}
	if _, err = p.store.SetEnabled(ctx, item.Package.ID, item.Revision, true); err != nil {
		t.Fatal(err)
	}
	next, err := f.manager.receivedVoiceAccess(ctx, n.msg)
	if err != nil || next.scope == access.scope || access.check(ctx) == nil {
		t.Fatal("re-enabled stale access", err)
	}
	n.msg.SenderID = "different"
	if next.check(ctx) == nil {
		t.Fatal("reassigned source remained valid")
	}
}

func TestSpeechPluginRejectsCredentialInProviderReply(t *testing.T) {
	_, _, p := speechPluginFixture(t)
	j, c := speechPluginJob(p)
	p.post = func(context.Context, string, map[string]string, json.RawMessage, int64, time.Duration) (json.RawMessage, error) {
		return json.RawMessage(`{"output":{"audio":{"url":"https://audio.example/a.wav?key=synthetic-private\u002dkey"}}}`), nil
	}
	reply, err := p.Service(t.Context(), j, c, "wechat/model_request", speechPluginRequest(p))
	if err == nil || len(reply) != 0 || len(p.providerReply) != 0 || strings.Contains(err.Error(), "synthetic-private") {
		t.Fatal("credential returned")
	}
	if code, text := speechTestFailure(errors.New("speech_plugin_invalid: synthetic-private-key")); code != 502 || strings.Contains(text, "synthetic-private") {
		t.Fatal(code, text)
	}
}
