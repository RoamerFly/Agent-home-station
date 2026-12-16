package bilidesktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/workbench/assistant"
)

func TestAccountLibrary(t *testing.T) {
	root := t.TempDir()
	drafts := assistant.New(root, "bilibili")
	count := 0
	failing := false
	l := New(root, drafts.ChangeAccount)
	l.client.Transport = fixtureTransport{func(string) { count++ }, func() bool { return failing }}
	drafts.ActiveAccount = l.Active
	defer l.Close()
	run := func(q query) map[string]any {
		t.Helper()
		v, e := l.execute(context.Background(), q)
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), "fixture-") {
			t.Fatal("session leaked")
		}
		return v.(map[string]any)
	}
	begin := run(query{Action: "login_begin"})
	if begin["qr_image"] == "" {
		t.Fatal("QR missing")
	}
	first := run(query{Action: "login_poll", LoginID: begin["login_id"].(string)})
	rev := first["revision"].(string)
	q := query{Action: "works", Cache: "sync", Kind: "video", MID: "101", Revision: rev}
	works := run(q)["items"].([]work)
	if len(works) != 1 || !works[0].HasCover {
		t.Fatal("missing works")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+MediaPath+"{key}/{id}/{kind}", l.Media)
	media := func(prefix, kind, site string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", prefix+kind, nil)
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set("Sec-Fetch-Dest", "video")
		r.Header.Set("Range", "bytes=2-6")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		if rr.Code != want {
			t.Fatalf("%s got %d want %d", kind, rr.Code, want)
		}
		if want == 206 && (rr.Header().Get("Content-Range") == "" || rr.Body.String() != string(fixtureMP4[2:7])) {
			t.Fatal("wrong range")
		}
	}
	prefix := works[0].Media
	countAtRefresh := count
	media(prefix, "cover", "same-origin", 200)
	media(prefix, "video", "cross-site", 403)
	media(strings.Replace(prefix, "BV1DEMO00001", "BV1DEMO00002", 1), "video", "same-origin", 403)
	if countAtRefresh != count {
		t.Fatal("unexpected platform call")
	}
	media(prefix, "video", "same-origin", 206)
	failing = true
	media(prefix, "video", "same-origin", 409)
	failing = false
	note := query{Action: "note", Cache: "local", Kind: "video", MID: q.MID, Revision: q.Revision, Work: works[0].ID, Note: &ownerNote{Text: "合成私有备注"}}
	saved := run(note)
	if saved["note"] != note.Note.Text || saved["version"] == "" {
		t.Fatal("note save")
	}
	if _, err := l.execute(t.Context(), note); err == nil {
		t.Fatal("stale note overwritten")
	}
	note.Note = nil
	if run(note)["note"] != saved["note"] {
		t.Fatal("saved note lost")
	}
	q.Action, q.Work, q.Page, q.Size = "comments", "BV1DEMO00001", 1, 20
	if run(q)["not_synced"] == true {
		t.Fatal("sync failed")
	}
	failing = true
	if run(q)["sync_warning"] == nil {
		t.Fatal("failed refresh not reported")
	}
	q.Cache, q.Action, q.Root = "local", "thread", "101"
	before := count
	if len(run(q)["replies"].([]map[string]any)) != 1 || count != before {
		t.Fatal("snapshot not kept offline")
	}
	q.Cache = "sync"
	failing = false
	var paths []string
	l.client.Transport = fixtureTransport{func(path string) { paths = append(paths, path) }, func() bool { return failing }}
	refreshed := run(q)
	if refreshed["sync_warning"] != nil || refreshed["picture_revision"] == nil || len(refreshed["replies"].([]map[string]any)) != 1 || strings.Join(paths, ",") != "/x/web-interface/nav,/x/v2/reply/reply" {
		t.Fatalf("single thread refresh: %v, %v", paths, refreshed)
	}
	failing = true
	if out := run(q); out["sync_warning"] == nil || out["synced_at"] != refreshed["synced_at"] || len(out["replies"].([]map[string]any)) != 1 {
		t.Fatalf("lost cached thread: %v", out)
	}
	q.Cache = "local"
	if _, err := l.execute(t.Context(), query{Action: "login", Cookie: "SESSDATA=fixture-second; bili_jct=fixture-csrf; DedeUserID=101", Revision: rev}); err == nil {
		t.Fatal("accepted wrong account")
	}
	if a, err := l.session(); err != nil || a.Revision != rev || a.MID != "101" {
		t.Fatal("failed login replaced the active account")
	}
	second := run(query{Action: "login", Cookie: "SESSDATA=fixture-second; bili_jct=fixture-csrf", Revision: rev})
	media(prefix, "cover", "same-origin", 403)
	media(prefix, "video", "same-origin", 403)
	if _, e := l.execute(t.Context(), q); e != errChanged {
		t.Fatal("old revision accepted")
	}
	q.Revision = second["revision"].(string)
	if _, e := l.execute(t.Context(), q); e != errChanged {
		t.Fatal("foreign scope accepted")
	}
	q.MID = "202"
	if _, e := l.execute(t.Context(), q); e == nil {
		t.Fatal("foreign work readable")
	}
	for _, name := range []string{"account.bin", "browse.sqlite"} {
		raw, e := os.ReadFile(filepath.Join(l.dir, name))
		if e != nil || strings.Contains(string(raw), "fixture-") || strings.Contains(string(raw), "主评论101") || strings.Contains(string(raw), "合成私有备注") {
			t.Fatal("missing or unprotected storage", name)
		}
	}
}
