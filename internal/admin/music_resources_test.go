package admin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMusicResourceLibraryRevocationAndReceipt(t *testing.T) {
	f, p, _ := localMusicPluginFixture(t, "http://127.0.0.1:8765")
	f.manager.config.Companion.Permissions.SendFile = true
	source := p.trace
	source.Thread = "source-room"
	song, err := f.manager.rememberAssetFormats(source, assetOriginal{Data: syntheticReferenceWAV(t, 1), MIME: "audio/wav", Filename: "source.wav", URL: "https://example.org/recording.wav"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := &songSpec{Reference: song.ID, ReferenceHash: song.Hash, Mode: "cover"}
	ctx, binding, err := p.guardMusicSubmission(t.Context(), spec, "file")
	if err != nil || binding == "" || checkOutputAuthority(ctx) != nil {
		t.Fatal("shared recording inaccessible", err)
	}
	task := agentTask{Sender: p.trace.Sender, MusicSpec: spec, MusicResources: binding}
	if err := p.checkMusicResources(ctx, task, true); err != nil {
		t.Fatal(err)
	}
	// An operation can survive a crash before its task is written. A new
	// registration cannot adopt that recording or trigger a second submit.
	count := 0
	claim := func(ctx context.Context, stamp string) (string, error) {
		return p.claimBoundCall(ctx, "music_local_start", json.RawMessage(`{"title":"synthetic"}`), nil, stamp, func() (any, error) { count++; return map[string]string{"id": "original"}, nil })
	}
	first, err := claim(ctx, binding)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := newAgentControl(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	f.manager.agent = reopened
	if got, err := claim(ctx, binding); err != nil || got != first || count != 1 {
		t.Fatal("receipt not restored", err)
	}
	if got, err := claim(ctx, "changed"); err == nil || got != "" || count != 1 {
		t.Fatal("receipt rebound or repeated")
	}
	song.URL = ""
	if err := f.manager.saveAssets([]mediaAsset{song}); err != nil {
		t.Fatal(err)
	}
	if checkOutputAuthority(ctx) == nil || p.checkMusicResources(ctx, task, true) == nil {
		t.Fatal("removed shared song still visible")
	}
	if _, err := p.submitBoundMusic(ctx, "music_local_start", "/jobs", json.RawMessage(`{}`), nil, spec, binding); err == nil {
		t.Fatal("withdrawn input used")
	}
}

func TestMusicResourceRegisteredWeightChange(t *testing.T) {
	f, p, _ := localMusicPluginFixture(t, "http://127.0.0.1:8765")
	dir := f.manager.publicVoiceLibrary()
	if err := ensureManaged(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "synthetic.pth")
	data := []byte("synthetic model")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	voice := voiceEntry{ID: "singer", ProfileID: "synthetic-profile", Engine: "RVC", Weights: []voiceFile{{Kind: "rvc", Relative: "synthetic.pth", Bytes: int64(len(data)), Hash: namedSpeechSHA(data)}}}
	catalog, _ := json.Marshal(map[string]any{"items": []voiceEntry{voice}})
	if err := writePrivate(filepath.Join(dir, "catalog.json"), catalog); err != nil {
		t.Fatal(err)
	}
	spec := &songSpec{VoiceProfile: voice.ProfileID, VoiceID: voice.ID}
	binding, err := p.musicResourceDigest(t.Context(), spec, p.trace.Sender, true)
	if err != nil || binding == "" {
		t.Fatal(err)
	}
	task := agentTask{Sender: p.trace.Sender, MusicSpec: spec, MusicResources: binding}
	if err := os.WriteFile(path, []byte("different model"), 0600); err != nil {
		t.Fatal(err)
	}
	if p.checkMusicResources(t.Context(), task, true) == nil {
		t.Fatal("replaced weight accepted")
	}
}
