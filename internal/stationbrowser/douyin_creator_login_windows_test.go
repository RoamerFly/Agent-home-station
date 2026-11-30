//go:build windows

package stationbrowser

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestCreatorWorksLoginVerifiesInTheOpenWindow(t *testing.T) {
	if !Available() {
		t.Skip("Microsoft Edge unavailable")
	}
	_, work := syntheticCreatorWork(t)
	work["author"] = map[string]any{"uid": "123456789012345678"}
	var rejected atomic.Bool
	rejected.Store(true)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/creator-micro/content/manage":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if rejected.Load() {
				_, _ = w.Write([]byte(`<!doctype html><script>fetch('/janus/douyin/creator/pc/work_list?status=0&count=12&max_cursor=0')</script>`))
			} else {
				_, _ = w.Write([]byte(`<!doctype html><script>
fetch('/janus/douyin/creator/pc/work_list?status=0&count=12&max_cursor=0');
setTimeout(()=>fetch('/janus/douyin/creator/pc/work_list?status=0&count=12&max_cursor=0&retry=1'),150);
</script>`))
			}
		case "/janus/douyin/creator/pc/work_list":
			requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if rejected.Load() || r.URL.Query().Get("retry") != "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 8})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 0, "has_more": false, "aweme_list": []any{work}})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	target := server.URL + "/creator-micro/content/manage"
	window, err := openDouyinLogin(ctx, filepath.Join(t.TempDir(), "creator-profile"), target, false)
	if err != nil {
		t.Fatal(err)
	}
	defer window.Close(context.Background())
	if window.pageSession == "" || window.target != target {
		t.Fatal("visible login page session was not retained")
	}
	if _, err := verifyCreatorWorksInLogin(ctx, window.session, window.pageSession, target); !errors.Is(err, ErrCreatorWorksAccessRejected) || !window.Active() {
		t.Fatalf("rejected works response = %v; window must remain open", err)
	}
	rejected.Store(false)
	page, err := verifyCreatorWorksInLogin(ctx, window.session, window.pageSession, target)
	if err != nil || page.Account == "" || len(page.PageIDs) != 1 || page.PageIDs[0] != work["aweme_id"] || requests.Load() < 3 {
		t.Fatalf("verified works page = %+v, err = %v, requests = %d", page, err, requests.Load())
	}
}
