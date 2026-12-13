package douyindesktop

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicationLocalOnly(t *testing.T) {
	l, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err = l.setSession(session{Account: "owner", Profile: "test"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	l.RegisterPublications(mux)
	rev := l.session.Revision
	call := func(op string, body any, want int) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(body)
		if b, ok := body.([]byte); ok {
			raw = b
		}
		rr := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/publishing/"+op+"?name=clip.mp4&login="+url.QueryEscape(rev), bytes.NewReader(raw))
		mux.ServeHTTP(rr, r)
		if rr.Code != want {
			t.Fatalf("%s %d %s", op, rr.Code, rr.Body.String())
		}
		var result map[string]any
		if want == 200 {
			if err := json.Unmarshal(rr.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	data := []byte("0000ftypisommedia")
	call("import", []byte("not a video container"), 409)
	first := call("import", data, 200)
	if call("import", data, 200)["id"] != first["id"] {
		t.Fatal("reimported duplicate")
	}
	items := call("materials", nil, 200)["items"].([]any)
	if len(items) != 1 {
		t.Fatal(items)
	}
	link := items[0].(map[string]any)["preview_url"].(string)
	preview := func(link, site string, want int) {
		t.Helper()
		rr := httptest.NewRecorder()
		req := httptest.NewRequest("GET", link, nil)
		req.Header.Set("Sec-Fetch-Site", site)
		req.Header.Set("Sec-Fetch-Dest", "video")
		req.Header.Set("Range", "bytes=1-5")
		mux.ServeHTTP(rr, req)
		if rr.Code != want || want == 206 && !bytes.Equal(rr.Body.Bytes(), data[1:6]) {
			t.Fatalf("preview %d", rr.Code)
		}
	}
	preview(link, "same-origin", 206)
	preview(link, "cross-site", 404)
	preview(link+"1", "same-origin", 404)
	q := map[string]any{"app_id": "douyin", "title": "合成草稿", "artifact_ids": []string{first["id"].(string)}, "key": "local-draft-01"}
	saved := call("draft", q, 200)
	id := saved["job_id"]
	if id == nil || call("draft", q, 200)["job_id"] != id {
		t.Fatal("duplicate draft")
	}
	review := map[string]any{"app_id": "douyin", "job_id": id}
	if r := call("review", review, 200); r["local_only"] != true || r["targets"] != nil || r["platform_options"].(map[string]any)["visibility"] != "private" {
		t.Fatal(r)
	}
	for _, op := range []string{"submit", "approve", "resume", "publish"} {
		call(op, review, 409)
	}
	q["job_id"], q["revision"], q["manifest_sha256"] = id, saved["revision"], saved["manifest_sha256"]
	for _, bad := range []any{map[string]any{"visibility": "unknown"}, map[string]any{"visibility": "public", "tags": []string{"two tags"}}, map[string]any{"visibility": "friends", "url": "other"}} {
		q["platform_options"] = bad
		call("revise", q, 409)
	}
	q["platform_options"] = map[string]any{"visibility": "friends", "tags": []string{"#示例"}}
	q["body"] = strings.Repeat("字", 1000)
	call("revise", q, 409)
	q["body"] = "修改"
	updated := call("revise", q, 200)
	if updated["job_id"] != id || updated["manifest_sha256"] == saved["manifest_sha256"] {
		t.Fatal(updated)
	}
	call("revise", q, 409)
	call("cancel", q, 409)
	if e := l.setSession(session{Account: "other", Profile: "other"}); e != nil {
		t.Fatal(e)
	}
	call("review", review, 409)
	preview(link, "same-origin", 404)
	rev = l.session.Revision
	call("review", review, 409)
	if len(call("materials", nil, 200)["items"].([]any)) != 0 {
		t.Fatal("cross account media")
	}
	if e := l.setSession(session{Account: "owner", Profile: "back"}); e != nil {
		t.Fatal(e)
	}
	rev = l.session.Revision
	if got := call("review", review, 200); got["body"] != "修改" {
		t.Fatal(got)
	}
	files, e := filepath.Glob(filepath.Join(l.dir, "Publications", "*", "*.mp4"))
	if e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
	data[len(data)-1] = 'X'
	if e := os.WriteFile(files[0], data, 0600); e != nil {
		t.Fatal(e)
	}
	call("review", review, 409)
	q["manifest_sha256"] = updated["manifest_sha256"]
	call("cancel", q, 200)
	call("review", review, 409)
}

func TestPublicationImportNameAndSession(t *testing.T) {
	l, q := interactionFixture(t)
	s := publicationService{library: l}
	a, e := s.session(q.Revision)
	if e != nil {
		t.Fatal(e)
	}
	raw := []byte("1234ftypisommedia")
	for _, name := range []string{"../a.mp4", "a\\b.mp4", "a:foo.mp4", "a.webm", "bad.txt"} {
		if _, e := s.importVideo(t.Context(), a, name, bytes.NewReader(raw), int64(len(raw))); e == nil {
			t.Fatal(name)
		}
	}
	l.session.Revision = "revoked"
	if _, e := s.importVideo(t.Context(), a, "clip.mp4", bytes.NewReader(raw), int64(len(raw))); e == nil {
		t.Fatal("changed account")
	}
	if b, e := s.materials(a); e != nil || len(b) != 0 {
		t.Fatal(e, b)
	}
}
