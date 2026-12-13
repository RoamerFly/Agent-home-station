package station

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wechat-bot/internal/companion"
)

func TestCreatorLocalDraftIsPersistedWithoutPublishAction(t *testing.T) {
	f, id := creatorVideoDraft(t, []byte("synthetic creator video"))
	// Creator drafts share the local ledger. An agent cannot read or cancel
	// a draft from a different workbench, even with its actual job ID.
	publisher, actor, err := f.handler.chat.publicationHost()
	if err != nil {
		t.Fatal(err)
	}
	other := publisher.WithApplicationScope(func(app string) bool { return app == "douyin" })
	other = other.WithApplicationScope(func(string) bool { return true })
	if _, err := other.ReviewForOwner(t.Context(), actor, "bilibili", id); err == nil {
		t.Fatal("cross-application owner review")
	}
	if page, err := other.List(t.Context(), actor, "local", 0, 10); err != nil || len(page.Items) != 0 {
		t.Fatal("cross-application draft", page, err)
	}
	for _, action := range []string{"status", "cancel"} {
		if _, err := other.Action(t.Context(), actor, id, action); err == nil {
			t.Fatalf("unexpected %s", action)
		}
	}
	for _, app := range []string{"bilibili", "douyin"} {
		code, listing := f.request("GET", "/api/local/publications?app_id=local&creator_app="+app, nil, false)
		if code != http.StatusOK {
			t.Fatalf("list %s: %d %#v", app, code, listing)
		}
		items := listing["tasks"].(map[string]any)["items"].([]any)
		if app == "douyin" {
			if len(items) != 0 {
				t.Fatalf("unrelated application received draft: %#v", items)
			}
			continue
		}
		if len(items) != 1 {
			t.Fatalf("saved draft missing: %#v", items)
		}
		item := items[0].(map[string]any)
		if item["job_id"] != id || item["title"] != "私密验收" {
			t.Fatalf("unexpected saved draft: %#v", item)
		}
		actions := item["available_actions"].([]any)
		if len(actions) != 2 || actions[0] != "cancel" || actions[1] != "review" {
			t.Fatalf("unexpected local draft actions: %#v", actions)
		}
	}
	code, result := f.request("POST", "/api/local/publications", map[string]any{"action": "submit", "job_id": id}, true)
	if code < 400 || result["remote_id"] != nil {
		t.Fatalf("local-only draft was accepted for submission: %d %#v", code, result)
	}
}

func creatorVideoDraft(t *testing.T, body []byte) (*localHomeFixture, string) {
	t.Helper()
	f := registeredCreatorFixture(t, "bilibili")
	source := filepath.Join(f.root, "home", "works", "test.mp4")
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("synthetic video payload"), 0600); err != nil {
		t.Fatal(err)
	}
	store, in, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	in.Thread = companion.LocalCreatorThread(in.Sender, "bilibili")
	in.Text, in.TraceID = "制作测试视频", "private-creator-video"
	now := time.Now().UTC()
	in.MessageTime = now.Format(time.RFC3339Nano)
	in.Source = &companion.SourceRef{MessageID: in.TraceID}
	if err := store.Observe(in, localConversationConfig(""), now); err != nil {
		t.Fatal(err)
	}
	origin, ok := store.SourceForInput(in)
	if !ok {
		t.Fatal("creator request source missing")
	}
	// A creator thread may register only its own workbench files.
	input := localArtifactInput{Path: "works/test.mp4", Key: in.TraceID, homeFile: true}
	if _, err := f.handler.home.artifacts.publish(t.Context(), input, origin); err == nil {
		t.Fatal("creator source accepted a file from the main workspace")
	}
	access := &localWorkspaceAccess{home: f.handler.home, appID: "bilibili"}
	grant, err := access.resolve()
	if err != nil {
		t.Fatal(err)
	}
	path, err := localWorkspacePath(grant, input.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	artifact, err := f.handler.home.artifacts.publishFile(t.Context(), input, origin, access, grant, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	code, draft := f.request("POST", "/api/local/publications/creator-draft", map[string]any{
		"app_id": "bilibili", "title": "私密验收", "artifact_ids": []string{artifact.ID},
	}, true)
	if code != http.StatusOK || draft["state"] != "local_draft" || draft["remote_id"] != nil {
		t.Fatalf("draft: %d %#v", code, draft)
	}
	return f, draft["job_id"].(string)
}
