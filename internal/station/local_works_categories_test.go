package station

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalWorksCategoriesAndBatchTempCleanup(t *testing.T) {
	base := t.TempDir()
	f := newLocalHomeFixture(t, filepath.Join(base, "data"), filepath.Join(base, "workspaces"))
	code, session := f.request("GET", "/api/session", nil, false)
	if code != http.StatusOK {
		t.Fatalf("session: %d %#v", code, session)
	}
	f.csrf, _ = session["csrf"].(string)
	if code, home := f.request("POST", "/api/local/home", map[string]string{"action": "initialize"}, true); code != http.StatusOK {
		t.Fatalf("home: %d %#v", code, home)
	}
	worksTestFile(t, f.root, "home/works/finished.mp4", "finished video")
	worksTestFile(t, f.root, "home/works/job/recipe.md", "one-time recipe")
	worksTestFile(t, f.root, "home/works/job/README.md", "working note")
	worksTestFile(t, f.root, "home/works/job/preview_h3/frame.mp4", "intermediate preview")
	worksTestFile(t, f.root, "home/works/music-experiments/demo.wav", "experiment")
	worksTestFile(t, f.root, "home/workflows/comfyui/registry.json", "registered workflow")
	worksTestFile(t, f.root, "home/templates/prompt.md", "template")
	worksTestFile(t, f.root, "home/Temp/draft-a.txt", "temporary A")
	worksTestFile(t, f.root, "home/Temp/draft-b.txt", "temporary B")

	code, listed := f.request("GET", "/api/local/works", nil, false)
	if code != http.StatusOK || len(worksRows(t, listed)) != 1 || worksRows(t, listed)[0]["name"] != "finished.mp4" || worksRows(t, listed)[0]["category"] != "works" {
		t.Fatalf("only finished works should be listed: %d %#v", code, listed)
	}
	finished := worksRows(t, listed)[0]
	code, listed = f.request("GET", "/api/local/works?category=templates", nil, false)
	if code != http.StatusOK || len(worksRows(t, listed)) != 2 {
		t.Fatalf("templates: %d %#v", code, listed)
	}
	for _, item := range worksRows(t, listed) {
		if item["category"] != "templates" || item["can_trash"] != false || item["can_rename"] != false {
			t.Fatal("active templates must remain readable", item)
		}
	}
	code, listed = f.request("GET", "/api/local/works?category=temp", nil, false)
	if code != http.StatusOK || len(worksRows(t, listed)) != 2 {
		t.Fatalf("temporary files: %d %#v", code, listed)
	}
	selected := make([]map[string]string, 0, 3)
	for _, item := range worksRows(t, listed) {
		if item["category"] != "temp" || item["can_trash"] != true {
			t.Fatal("temporary item cannot be cleaned", item)
		}
		selected = append(selected, map[string]string{"id": item["id"].(string), "expected_version": item["version"].(string)})
	}
	selected = append(selected, map[string]string{"id": finished["id"].(string), "expected_version": finished["version"].(string)})
	code, batch := f.request("POST", "/api/local/works/batch-trash", map[string]any{"items": selected}, true)
	if code != http.StatusOK || len(batch["moved"].([]any)) != 2 || len(batch["failed"].([]any)) != 1 {
		t.Fatalf("batch cleanup and rejection: %d %#v", code, batch)
	}
	for _, name := range []string{"draft-a.txt", "draft-b.txt"} {
		if _, err := os.Stat(filepath.Join(f.root, "home", "Temp", name)); !os.IsNotExist(err) {
			t.Fatalf("temporary file still active: %s %v", name, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(f.root, "home", "works", "finished.mp4")); err != nil || string(data) != "finished video" {
		t.Fatalf("batch cleanup touched finished work: %q %v", data, err)
	}
	code, listed = f.request("GET", "/api/local/works?status=trash&category=temp", nil, false)
	if code != http.StatusOK || len(worksRows(t, listed)) != 2 {
		t.Fatalf("temporary trash view: %d %#v", code, listed)
	}
	for _, item := range worksRows(t, listed) {
		if item["category"] != "temp" || item["can_restore"] != true {
			t.Fatal("temporary cleanup is not recoverable", item)
		}
	}
	code, listed = f.request("GET", "/api/local/works?status=trash&category=works", nil, false)
	if code != http.StatusOK || len(worksRows(t, listed)) != 0 {
		t.Fatalf("temporary trash leaked into finished works: %d %#v", code, listed)
	}
	if code, _ := f.request("GET", "/api/local/works/"+workID("file", "home", "works/job/recipe.md"), nil, false); code != http.StatusNotFound {
		t.Fatal("old one-time recipe still exposed as a work", code)
	}
}
