package station

// Compiled only with the synthetic OAuth and publication transport overlay.
import (
	"fmt"
	"net/url"
	"os"
	"testing"
)

func TestStationPublicationPeer(t *testing.T) {
	body, err := os.ReadFile("video.mp4")
	if err != nil {
		t.Fatal(err)
	}
	f, id := creatorVideoDraft(t, body)
	const oauth = "/api/local/apps/bilibili/publication-oauth"
	const callback = "https://callbacks.example.test/bilibili"
	begin := map[string]any{"action": "begin", "revision": "unconfigured", "client_id": "fixture-app", "app_secret": "fixture-app-secret", "redirect_uri": callback, "enabled": true}
	code, attempt := f.request("POST", oauth, begin, true)
	link, err := url.Parse(fmt.Sprint(attempt["authorize_url"]))
	if code != 200 || err != nil || link.Query().Get("state") == "" {
		t.Fatalf("begin %d %v", code, attempt)
	}
	reply := callback + "?" + url.Values{"code": {"fixture-code"}, "state": {link.Query().Get("state")}}.Encode()
	code, done := f.request("POST", oauth, map[string]string{"action": "complete", "callback_url": reply}, true)
	if code != 200 {
		t.Fatalf("complete %d %v", code, done)
	}
	const review = "/api/local/publications/review"
	code, view := f.request("GET", review+"?app_id=bilibili&job_id="+id, nil, false)
	if code != 200 || view["prior_submission"] != nil {
		t.Fatalf("review %d %v", code, view)
	}
	targets, ok := view["targets"].([]any)
	if !ok || len(targets) != 1 {
		t.Fatalf("missing target %v", view)
	}
	approve := map[string]any{"app_id": "bilibili", "job_id": id, "revision": view["revision"],
		"manifest_sha256": view["task"].(map[string]any)["manifest_sha256"],
		"connection_id":   targets[0].(map[string]any)["connection_id"], "title": "并发投稿",
		"platform_options": map[string]any{"category_id": 17, "copyright": 1, "tags": []string{"合成"}}}
	code, posted := f.request("POST", review, approve, true)
	if code != 200 || posted["state"] != "accepted" {
		t.Fatalf("approval %d %v", code, posted)
	}
	code, shared := f.request("POST", "/api/local/publications", map[string]string{"action": "share-bilibili"}, true)
	if code != 200 || fmt.Sprint(shared["added"]) != "0" {
		t.Fatalf("share %d %v", code, shared)
	}
}
