package admin

import (
	"encoding/json"
	"testing"

	"wechat-bot/internal/companion"
)

func TestGeneratedSongHistoryAndRecipeStayWithOriginalTask(t *testing.T) {
	f, access, _ := localMusicPluginFixture(t, "http://127.0.0.1:8765")
	f.manager.native = &fullMusicStager{fakeTools: &fakeTools{fakeNative: f.native}}
	f.manager.config.Companion.Permissions.SendFile = true
	f.manager.config.GroupRules = []GroupRule{{ID: "room@chatroom", Mode: "mention"}}
	p, _, _ := f.manager.toolAccess()
	trace := access.trace
	trace.Thread = "room@chatroom"
	trace.IsGroup = true
	trace.Source = nil
	audio := []byte("synthetic same output")
	stage := func(sender string) (agentTask, string) {
		t.Helper()
		trace.Sender = sender
		trace.TraceID = "trace-" + sender
		p.SetTrace(trace)
		spec := &songSpec{Lyrics: "lyrics-" + sender, Mode: "original"}
		task := agentTask{ID: "task-" + sender, Sender: sender, Account: trace.Account, Thread: trace.Thread, MusicJob: "job-" + sender, MusicSpec: spec, State: "completed"}
		if err := f.manager.agent.task(task); err != nil {
			t.Fatal(err)
		}
		result, err := p.stageSongOutputSpec(t.Context(), audio, "audio/flac", "歌曲"+sender, "file", spec, localSongOrigin(task))
		var out struct{ Media []companion.GeneratedMedia }
		if err != nil || json.Unmarshal([]byte(result), &out) != nil || len(out.Media) != 1 || out.Media[0].AssetID == "" {
			t.Fatal(err, result)
		}
		return task, out.Media[0].AssetID
	}
	taskA, a := stage("alice")
	_, b := stage("bob")
	if a == b {
		t.Fatal("identical audio merged task histories")
	}
	if err := f.manager.agent.retireSettled(); err != nil {
		t.Fatal(err)
	}
	reopened, err := newAgentControl(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	f.manager.agent = reopened
	expect := func(id string, allowed bool) {
		t.Helper()
		rows, err := f.manager.findAssets(p.trace, id, "", "")
		if err != nil || (len(rows) == 1) != allowed {
			t.Errorf("catalogue access: %v, %d", err, len(rows))
		}
		if _, err := p.assetHistoryPage(id, 0, 20); (err == nil) != allowed {
			t.Errorf("history: %v", err)
		}
		if _, _, err := p.referenceAsset(id); (err == nil) != allowed {
			t.Errorf("reference: %v", err)
		}
		if _, err := p.artifactAsset(id, ""); (err == nil) != allowed {
			t.Errorf("artifact: %v", err)
		}
		if _, err := p.reuseAsset(t.Context(), id, "file"); (err == nil) != allowed {
			t.Errorf("reuse: %v", err)
		}
	}
	expect(a, false)
	expect(b, true)
	trace.Sender = taskA.Sender
	trace.TraceID = "new-request"
	p.SetTrace(trace)
	expect(a, true)
	expect(b, false)
	if _, ok := p.Media(a + "-file"); !ok {
		t.Fatal("authorized alias unavailable")
	}
	if _, ok := p.Media(b + "-file"); ok {
		t.Fatal("previous requester's alias survived")
	}
	page, err := f.manager.memory.SearchGlobal(t.Context(), companion.GlobalQuery{Labels: map[string]string{assetScope(trace): "synthetic group"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		if item["asset_id"] == a || item["asset_id"] == b {
			t.Fatal("generated song in shared memory index")
		}
	}
	items, err := f.manager.loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	for i := range items {
		if items[i].ID == a {
			items[i].Song = nil
			items[i].Music = nil
		}
	}
	if err := f.manager.saveAssets(items); err != nil {
		t.Fatal(err)
	}
	expect(a, false)
	if _, ok := p.Media(a + "-file"); ok {
		t.Fatal("orphaned alias survived")
	}
}

func TestSharedLibraryReplayKeepsSourceHistoryPrivate(t *testing.T) {
	f, access, _ := localMusicPluginFixture(t, "http://127.0.0.1:8765")
	f.manager.native = &fakeTools{fakeNative: f.native}
	f.manager.config.Companion.Permissions.SendFile = true
	p, _, _ := f.manager.toolAccess()
	p.SetTrace(access.trace)
	source := p.trace
	source.Thread = "source-room"
	source.Sender = "original"
	source.TraceID = "original"
	original := assetOriginal{Data: []byte("published recording"), URL: "https://example.org/public.wav", MIME: "audio/wav", Filename: "public.wav"}
	a, err := f.manager.rememberAssetFormats(source, original, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.reuseAsset(t.Context(), a.ID, "file"); err != nil {
		t.Fatal(err)
	}
	items, err := f.manager.loadAssets()
	if err != nil || len(items) != 1 || len(items[0].Requests) != 1 || items[0].Requests[0].RequesterID != "original" {
		t.Fatal("cross-conversation association", err)
	}
	p.trace.Sender = ""
	if _, err := p.reuseAsset(t.Context(), a.ID, "file"); err == nil {
		t.Fatal("missing actor reused public song")
	}
}

func TestGeneratedSongCloudJobRevocation(t *testing.T) {
	f, p, policy := musicPluginFixture(t)
	job, _ := musicPluginJob(policy)
	job.Arguments = policy.arguments
	ctx := t.Context()
	store := policy.store
	job, _, err := store.CreateJob(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	job, err = store.ClaimJob(ctx, job.ID, job.Revision)
	if err != nil {
		t.Fatal(err)
	}
	job, err = store.CompleteJobWithPrivate(ctx, job.ID, job.Revision, nil, json.RawMessage(`{"status":"ok"}`), json.RawMessage(`{"synthetic":true}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.manager.rememberAssetFormats(p.trace, assetOriginal{Song: cloudSongOrigin(job), Data: []byte("cloud synthetic output"), MIME: "audio/mpeg", Filename: "cloud.mp3"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = p.referenceAsset(a.ID); err != nil {
		t.Fatal(err)
	}
	sender := p.trace.Sender
	p.trace.Sender = "another"
	if _, _, err = p.referenceAsset(a.ID); err == nil {
		t.Fatal("another requester read cloud song")
	}
	p.trace.Sender = sender
	i, err := store.Installed(ctx, "music")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetEnabled(ctx, "music", i.Revision, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err = p.referenceAsset(a.ID); err == nil {
		t.Fatal("disabled music job still usable")
	}
}
