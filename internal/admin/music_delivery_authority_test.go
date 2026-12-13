package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/linuxnative"
)

func TestSongDeliveryReopensUploadAndRechecksAuthority(t *testing.T) {
	for _, mode := range []string{"cached", "uncached"} {
		t.Run(mode, func(t *testing.T) {
			f, access, _ := localMusicPluginFixture(t, "http://127.0.0.1:8765")
			m := f.manager
			native := &fakeTools{fakeNative: f.native}
			m.native = native
			m.config.Companion.Permissions.Remember = mode == "cached"
			m.config.Companion.Permissions.SendFile = true
			p, _, _ := m.toolAccess()
			p.SetTrace(access.trace)
			task := agentTask{ID: "result-task", MusicJob: "result-job", Account: p.trace.Account, Thread: p.trace.Thread, Sender: p.trace.Sender, MusicSpec: &songSpec{Mode: "original"}, State: "waiting"}
			if err := m.agent.task(task); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			result, err := p.stageSongOutputSpec(ctx, []byte("synthetic same output"), "audio/flac", "合成验证", "file", task.MusicSpec, localSongOrigin(task))
			if err != nil || strings.Contains(result, "song_origin") || strings.Contains(result, task.ID) || strings.Contains(result, "requires_source_proof") {
				t.Fatal("invalid public result", err, result)
			}
			media, ok := p.Media("source-one")
			if !ok || (media.AssetID == "") != (mode == "uncached") || media.RequiresSourceProof != (mode == "uncached") {
				t.Fatal("missing output proof", media)
			}
			seed := bot.MediaSeed{Input: p.trace, SourceID: media.ID, Media: media, Trace: p.trace.TraceID}
			if m.tools, err = newToolStore(f.dir); err != nil {
				t.Fatal(err)
			}
			if m.agent, err = newAgentControl(f.dir); err != nil {
				t.Fatal(err)
			}
			if !m.authorizeMediaAttempt(ctx, seed) {
				t.Fatal("lost original authorization")
			}
			for _, change := range []string{"sender", "thread", "source", "format"} {
				bad := seed
				switch change {
				case "sender":
					bad.Input.Sender = "somebody"
				case "thread":
					bad.Input.Thread = "elsewhere"
				case "source":
					bad.SourceID = "different"
				case "format":
					bad.Media.Kind = "voice"
				}
				if m.authorizeMediaAttempt(ctx, bad) {
					t.Error("changed " + change + " accepted")
				}
			}
			if mode == "uncached" {
				bad := seed
				bad.Input.TraceID = "another-message"
				if m.authorizeMediaAttempt(ctx, bad) {
					t.Fatal("uncached upload reused in another turn")
				}
				if _, err = m.rememberLegacyAsset(seed.Input, media.Kind, media.ID); err == nil {
					t.Fatal("uncached upload promoted to permanent asset")
				}
				if items, err := m.loadAssets(); err != nil || len(items) != 0 {
					t.Fatal("uncached song entered history", err)
				}
			}
			f.login()
			request := linuxnative.ToolSend{ThreadID: seed.Input.Thread, Kind: media.Kind, SourceID: media.ID, IdempotencyKey: "unbound-manual"}
			if code, _, _ := f.request("POST", "/api/tools/send", request, true, true); code != 403 || native.submits.Load() != 0 {
				t.Fatal("raw handle bypassed requester", code)
			}
			m.config.Companion.Permissions.SendFile = false
			if m.authorizeMediaAttempt(ctx, seed) {
				t.Fatal("revoked file permission ignored")
			}
			m.config.Companion.Permissions.SendFile = true
			task.State = "cancelled"
			if err := m.agent.task(task); err != nil {
				t.Fatal(err)
			}
			if m.authorizeMediaAttempt(ctx, seed) {
				t.Fatal("cancelled task sent")
			}
			if _, ok = p.Media(media.ID); ok {
				t.Fatal("cancelled alias survived")
			}
			if _, err = m.rememberLegacyAsset(seed.Input, media.Kind, media.ID); err == nil {
				t.Fatal("cancelled task rebound to recovered source")
			}
		})
	}
}

func TestSongDeliveryForwardUsesCanonicalBatchAndOriginalTask(t *testing.T) {
	f, p, _ := forwardFixture(t)
	m := f.manager
	cfg := readLegacySpeechTestConfig(t, m)
	cfg.YuEEnabled, cfg.YuEEndpoint, cfg.YuEToken = true, "http://127.0.0.1:8765", "synthetic"
	writeLegacySpeechMigrationFixture(t, m, cfg)
	installLegacyLocalMusicPlugin(t, m)
	task := agentTask{ID: "song-request", Account: p.trace.Account, Thread: p.trace.Thread, Sender: p.trace.Sender, State: "waiting", MusicJob: "generated", MusicSpec: &songSpec{Mode: "original"}}
	if err := m.agent.task(task); err != nil {
		t.Fatal(err)
	}
	a, err := m.rememberAssetFormats(p.trace, assetOriginal{Data: []byte("synthetic audio"), MIME: "audio/flac", Filename: "synthetic.flac", Song: localSongOrigin(task), Music: task.MusicSpec}, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"asset_id": a.ID, "source_thread_id": p.trace.Thread, "target_thread_id": "source@chatroom", "kind": "file", "request_key": "forward"})
	result, err := p.Call(t.Context(), "wechat_send_media", raw)
	var response struct {
		ID string `json:"operation_id"`
	}
	if err != nil || json.Unmarshal([]byte(result), &response) != nil || response.ID == "" {
		t.Fatal("not queued", err, result)
	}
	batch, err := m.readCrossBatch(response.ID)
	if err != nil || len(batch.Parts) != 1 {
		t.Fatal("no canonical batch", err)
	}
	seed := batch.Parts[0]
	if !m.authorizeMediaAttempt(t.Context(), seed) {
		t.Fatal("authorized forwarding rejected")
	}
	changed := seed
	changed.Input.Thread = p.trace.Thread
	if m.authorizeMediaAttempt(t.Context(), changed) {
		t.Fatal("forwarding target changed")
	}
	task.State = "cancelled"
	if err := m.agent.task(task); err != nil {
		t.Fatal(err)
	}
	if m.authorizeMediaAttempt(t.Context(), seed) {
		t.Fatal("revoked source accepted after queueing")
	}
}

type songReceiptFixture struct {
	*fakeTools
	message linuxnative.Message
	job     linuxnative.ToolStatus
}

func (n *songReceiptFixture) Message(context.Context, string) (linuxnative.Message, error) {
	return n.message, nil
}
func (n *songReceiptFixture) ToolSendStatus(context.Context, string) (linuxnative.ToolStatus, error) {
	return n.job, nil
}

func TestSongDeliveryHistoricalReceiptCannotRebindSource(t *testing.T) {
	f, access, _ := localMusicPluginFixture(t, "http://127.0.0.1:8765")
	m := f.manager
	in := access.trace
	native := &songReceiptFixture{fakeTools: &fakeTools{fakeNative: f.native},
		message: linuxnative.Message{ID: in.TraceID, ThreadID: in.Thread, AccountID: in.Account, SenderID: in.Sender, Direction: "incoming"},
		job:     linuxnative.ToolStatus{ID: "old-job", AccountID: in.Account, ThreadID: in.Thread, SourceID: "source-one", State: "accepted", ServerID: "receipt"}}
	m.native = native
	m.config.Companion.Permissions.SendFile = true
	p, _, _ := m.toolAccess()
	p.SetTrace(in)
	task := agentTask{ID: "song-task", MusicJob: "song-job", Thread: in.Thread, Account: in.Account, Sender: in.Sender, MusicSpec: &songSpec{Mode: "original"}, State: "completed"}
	if err := m.agent.task(task); err != nil {
		t.Fatal(err)
	}
	if _, err := p.stageSongOutputSpec(t.Context(), []byte("synthetic"), "audio/flac", "合成", "file", task.MusicSpec, localSongOrigin(task)); err != nil {
		t.Fatal(err)
	}
	f.login()
	body := map[string]string{"trace": in.TraceID, "job_id": native.job.ID, "kind": "file"}
	check := func(expected int) {
		t.Helper()
		if code, _, _ := f.request("POST", "/api/media/recover", body, true, true); code != expected || native.submits.Load() != 0 {
			t.Fatal(code, expected)
		}
	}
	native.job.AccountID = "foreign"
	check(400)
	native.job.AccountID = in.Account
	native.message.SenderID = "another"
	check(400)
	native.message.SenderID = in.Sender
	check(200)
	check(200)
	body["trace"] = "switched"
	check(400)
	native.message.ID = body["trace"]
	check(409)
	if len(m.mediaSeeds) != 1 || m.mediaSeeds[0].Trace != in.TraceID || m.mediaSeeds[0].SourceID != native.job.SourceID {
		t.Fatal("replaced receipt")
	}
}

func TestSongDeliveryConversionRevokedBeforePublishingUpload(t *testing.T) {
	f, access, _ := localMusicPluginFixture(t, "http://127.0.0.1:8765")
	m := f.manager
	m.config.Companion.Permissions.SendVoice = true
	native := &outputAuthorityNative{fakeTools: &fakeTools{fakeNative: f.native}}
	m.native = native
	p, _, _ := m.toolAccess()
	p.SetTrace(access.trace)
	task := agentTask{ID: "song-conversion", Account: p.trace.Account, Thread: p.trace.Thread, Sender: p.trace.Sender, State: "waiting", MusicJob: "song-conversion-job", MusicSpec: &songSpec{Mode: "original"}}
	if err := m.agent.task(task); err != nil {
		t.Fatal(err)
	}
	a, err := m.rememberAssetFormats(p.trace, assetOriginal{Data: syntheticReferenceWAV(t, 2), MIME: "audio/wav", Filename: "synthetic.wav", Song: localSongOrigin(task), Music: task.MusicSpec}, nil)
	if err != nil {
		t.Fatal(err)
	}
	native.afterUpload = func(int) {
		task.State = "cancelled"
		if err := m.agent.task(task); err != nil {
			t.Fatal(err)
		}
	}
	if result, err := p.reuseAsset(t.Context(), a.ID, "voice"); err == nil || result != "" || native.uploads != 1 || len(p.media) != 0 {
		t.Fatal(result, err, native.uploads)
	}
	if _, ok := m.tools.source("synthetic-authority-part-1", p.trace.Account, "voice"); ok {
		t.Fatal("untrusted upload published")
	}
}
