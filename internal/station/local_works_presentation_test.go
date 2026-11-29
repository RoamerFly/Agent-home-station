package station

import (
	"bytes"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegisteredWorkRevealKeepsImmutableOriginalAndUsesPlayableName(t *testing.T) {
	base := t.TempDir()
	f := newLocalHomeFixture(t, filepath.Join(base, "data"), filepath.Join(base, "workspaces"))
	code, session := f.request("GET", "/api/session", nil, false)
	if code != http.StatusOK || session["authenticated"] != true {
		t.Fatalf("owner session: %d %#v", code, session)
	}
	f.csrf, _ = session["csrf"].(string)
	if code, home := f.request("POST", "/api/local/home", map[string]string{"action": "initialize"}, true); code != http.StatusOK {
		t.Fatalf("home: %d %#v", code, home)
	}
	source := filepath.Join(f.root, "home", "works", "comfy-video.mp4")
	content := []byte("synthetic video bytes retained in immutable artifact")
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	a, err := f.handler.home.artifacts.publish(t.Context(), localArtifactInput{Path: "works/comfy-video.mp4", Key: "works-presentation-video"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := "artifact-" + a.ID
	code, got := f.request("GET", "/api/local/works/"+id, nil, false)
	if code != http.StatusOK {
		t.Fatalf("get registered work: %d %#v", code, got)
	}
	item := got["item"].(map[string]any)
	if item["name"] != "comfy-video.mp4" || !strings.Contains(item["display_title"].(string), "视频作品") || item["preview_url"] == nil {
		t.Fatal("display metadata missing", item)
	}
	// A newly published work can reveal its still-identical workspace source.
	selected, err := f.handler.home.artifacts.artifactRevealPath(t.Context(), a)
	if err != nil || filepath.Clean(selected) != filepath.Clean(source) {
		t.Fatalf("source reveal: %q %v", selected, err)
	}
	// When the source disappears, a verified legacy-compatible copy is created
	// under a clear date folder with an extension Explorer can play.
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(base, "data", "artifacts", a.ID, "source.json")); err != nil {
		t.Fatal(err)
	}
	selected, err = f.handler.home.artifacts.artifactRevealPath(t.Context(), a)
	if err != nil || filepath.Ext(selected) != ".mp4" || !strings.Contains(selected, "成品展示") {
		t.Fatalf("display reveal: %q %v", selected, err)
	}
	if strings.Count(filepath.Base(selected), strings.TrimPrefix(a.ID, "work-")[:8]) != 1 {
		t.Fatalf("display filename repeats its identifier: %q", selected)
	}
	copyBytes, err := os.ReadFile(selected)
	if err != nil || !bytes.Equal(copyBytes, content) {
		t.Fatalf("display bytes: %v %v", copyBytes, err)
	}
	original, err := os.ReadFile(filepath.Join(base, "data", "artifacts", a.ID, "original"))
	if err != nil || !bytes.Equal(original, content) {
		t.Fatalf("immutable original changed: %v %v", original, err)
	}
	selectedAgain, err := f.handler.home.artifacts.artifactRevealPath(t.Context(), a)
	if err != nil || selectedAgain != selected {
		t.Fatalf("display reuse: %q %v", selectedAgain, err)
	}
	if err := os.WriteFile(selected, []byte("user-edited display copy"), 0600); err != nil {
		t.Fatal(err)
	}
	cleanCopy, err := f.handler.home.artifacts.artifactRevealPath(t.Context(), a)
	if err != nil || cleanCopy == selected || filepath.Ext(cleanCopy) != ".mp4" {
		t.Fatalf("edited display copy was overwritten or reveal failed: %q %v", cleanCopy, err)
	}
	if edited, err := os.ReadFile(selected); err != nil || string(edited) != "user-edited display copy" {
		t.Fatalf("edited copy lost: %q %v", edited, err)
	}
	code, listed := f.request("GET", "/api/local/works?application=home", nil, false)
	if code != http.StatusOK {
		t.Fatalf("list: %d %#v", code, listed)
	}
	for _, row := range worksRows(t, listed) {
		if strings.Contains(row["path"].(string), "成品展示") {
			t.Fatal("display copy duplicated in gallery", row)
		}
	}
	if code, rejected := f.request("PUT", "/api/local/works/"+id+"/title", map[string]string{"title": "bad/path"}, true); code != 400 {
		t.Fatalf("unsafe title accepted: %d %#v", code, rejected)
	}
	code, updated := f.request("PUT", "/api/local/works/"+id+"/title", map[string]string{"title": "小鲸鱼的冒险"}, true)
	if code != http.StatusOK || updated["item"].(map[string]any)["display_title"] != "小鲸鱼的冒险" {
		t.Fatalf("update title: %d %#v", code, updated)
	}
	code, got = f.request("GET", "/api/local/works/"+id, nil, false)
	if code != http.StatusOK || got["item"].(map[string]any)["display_title"] != "小鲸鱼的冒险" {
		t.Fatalf("title read: %d %#v", code, got)
	}
	code, searched := f.request("GET", "/api/local/works?application=home&q="+url.QueryEscape("小鲸鱼的冒险"), nil, false)
	if code != http.StatusOK || len(worksRows(t, searched)) != 1 || worksRows(t, searched)[0]["id"] != id {
		t.Fatalf("display title search: %d %#v", code, searched)
	}
	if _, err := os.Stat(cleanCopy); !os.IsNotExist(err) {
		t.Fatalf("obsolete generated copy retained: %v", err)
	}
	if edited, err := os.ReadFile(selected); err != nil || string(edited) != "user-edited display copy" {
		t.Fatalf("title update changed edited copy: %q %v", edited, err)
	}
	if _, err := f.handler.home.artifacts.readRecord(a.ID); err != nil {
		t.Fatalf("title changed immutable ID: %v", err)
	}
	selected, err = f.handler.home.artifacts.artifactRevealPath(t.Context(), a)
	if err != nil || !strings.Contains(filepath.Base(selected), "小鲸鱼的冒险") || filepath.Ext(selected) != ".mp4" {
		t.Fatalf("renamed display reveal: %q %v", selected, err)
	}
	code, updated = f.request("PUT", "/api/local/works/"+id+"/title", map[string]string{"title": "小鲸鱼的新旅程"}, true)
	if code != http.StatusOK || updated["item"].(map[string]any)["display_title"] != "小鲸鱼的新旅程" {
		t.Fatalf("second title update: %d %#v", code, updated)
	}
	if err := os.WriteFile(filepath.Join(base, "data", "artifacts", a.ID, "original"), []byte("damaged original"), 0600); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.request("GET", "/api/local/works/"+id, nil, false); code != http.StatusNotFound {
		t.Fatal("single work lookup bypassed original verification", code)
	}
}
