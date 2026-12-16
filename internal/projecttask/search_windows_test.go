package projecttask

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/tooltask"
)

func searchWorkspace(t *testing.T) (Access, string) {
	t.Helper()
	owner, root := selectWorkspace(t)
	if err := owner.Change("work", root, []string{"search", "read"}, false); err != nil {
		t.Fatal(err)
	}
	return owner, root
}

func TestSearchGrantAndPrivatePaths(t *testing.T) {
	owner, root := searchWorkspace(t)
	app := Access{State: owner.State, Caller: "douyin", Session: "demo"}
	writeSample(t, filepath.Join(root, "中文.txt"), []byte("inside"))
	writeSample(t, filepath.Join(root, ".env.中文"), []byte("inside"))
	writeSample(t, filepath.Join(root, "provider-key"), []byte("inside"))
	outside := filepath.Join(t.TempDir(), "hidden.txt")
	writeSample(t, outside, []byte("inside"))
	if err := os.Link(outside, filepath.Join(root, "中文-hardlink.txt")); err != nil {
		t.Fatal(err)
	}
	find := map[string]any{"content": "中文", "mode": "name"}
	body := map[string]any{"path": ".", "content": "inside"}
	if err := app.Change("work", "", []string{"search"}, false); err != nil {
		t.Fatal(err)
	}
	q := query(t, app, "server_search", find, "completed")
	hits := q.Result.(map[string]any)["matches"].([]map[string]any)
	if len(hits) != 1 || hits[0]["path"] != "中文.txt" || len(hits[0]) != 1 {
		t.Fatal(hits)
	}
	query(t, app, "server_search", body, "access_denied")
	query(t, app, "server_list", map[string]any{}, "access_denied")
	query(t, app, "server_read", map[string]any{"path": "中文.txt"}, "access_denied")
	if err := app.Change("work", "", []string{"read"}, false); err != nil {
		t.Fatal(err)
	}
	query(t, app, "server_search", body, "access_denied")
	if err := app.Change("work", "", []string{"search", "read"}, false); err != nil {
		t.Fatal(err)
	}
	r := query(t, app, "server_search", body, "completed").Result.(map[string]any)
	encoded, _ := json.Marshal(r)
	if r["total_matches"] != int64(1) || r["coverage_complete"] != false || bytes.Contains(encoded, []byte(root)) || bytes.Contains(encoded, []byte("hardlink")) {
		t.Fatal(r)
	}
	for _, bad := range []string{"../hidden.txt", "provider-key", ".env.中文", "中文-hardlink.txt", outside, "file:stream"} {
		query(t, app, "server_search", map[string]any{"path": bad, "content": "inside"}, "access_denied")
	}
	query(t, app, "server_search", map[string]any{"path": "missing.txt", "content": "inside"}, "not_found")
	for _, bad := range []map[string]any{{"content": ""}, {"content": "inside", "limit": 0}, {"content": "inside", "page_bytes": -1}, {"content": "x", "encoding": "base64"}, {"content": "x", "exclude_dirs": []string{".."}}, {"content": "x", "allow": "read"}} {
		query(t, app, "server_search", bad, "invalid_request")
	}
}

func TestSearchStreamingAndVersionedRead(t *testing.T) {
	a, root := searchWorkspace(t)
	name := "大文件.txt"
	// Cross a physical block, a page boundary inside UTF-8, and the old
	// line scan ceiling. A second occurrence overlaps the first by one rune.
	prefix := bytes.Repeat([]byte("x"), (5<<20)-3)
	data := append(prefix, []byte("\r\n甲乙甲乙甲")...)
	writeSample(t, filepath.Join(root, name), data)
	first := query(t, a, "server_search", map[string]any{"path": name, "content": "甲乙甲", "page_bytes": 5 << 20}, "partial")
	v := first.Result.(map[string]any)
	if v["stop_reason"] != "page_bytes" || v["bytes_scanned"] != int64(5<<20) || v["total_matches"] != int64(0) {
		t.Fatal(v)
	}
	cont := first.Continuation.(searchParams)
	limit := 1
	cont.Limit = &limit
	second := query(t, a, "server_search", cont, "partial")
	last := query(t, a, "server_search", second.Continuation, "completed")
	for i, q := range []QueryReply{second, last} {
		r := q.Result.(map[string]any)
		hits := r["matches"].([]map[string]any)
		if len(hits) != 1 || hits[0]["offset"] != int64(len(prefix)+2+i*6) || hits[0]["line"] != int64(2) {
			t.Fatal(r)
		}
		read := map[string]any{}
		for _, key := range []string{"path", "offset", "length", "resource_version"} {
			read[key] = hits[0][key]
		}
		out := query(t, a, "server_read", read, "completed")
		if out.Result.(map[string]any)["content"] != "甲乙甲" {
			t.Fatal(out)
		}
	}
	v = last.Result.(map[string]any)
	if v["total_bytes"] != int64(len(data)) || v["total_files"] != int64(1) || v["total_matches"] != int64(2) || v["coverage_complete"] != true {
		t.Fatal(v)
	}
	file := filepath.Join(root, "图.bin")
	writeSample(t, file, []byte{1, 0, 255, 0, 1})
	p := map[string]any{"path": "图.bin", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte{0, 255, 0}), "page_bytes": 1}
	var n int
	for i := 0; i < 5; i++ {
		state := "partial"
		if i == 4 {
			state = "completed"
		}
		q := query(t, a, "server_search", p, state)
		for _, hit := range q.Result.(map[string]any)["matches"].([]map[string]any) {
			if hit["offset"] != int64(1) {
				t.Fatal(hit)
			}
			n++
		}
		if q.Continuation != nil {
			b, _ := json.Marshal(q.Continuation)
			if err := json.Unmarshal(b, &p); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
}

func TestSearchTreeAndCursor(t *testing.T) {
	a, root := searchWorkspace(t)
	for _, name := range []string{"a", "omit"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a/1.txt", "a/2.txt", "a.txt", "omit/3.txt", "终点.txt"} {
		writeSample(t, filepath.Join(root, name), []byte("hit"))
	}
	if err := (Access{a.State, "wechat", "demo"}).Change("work", "", []string{"read", "search"}, false); err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"content": "hit", "max_files": 1, "exclude_dirs": []string{"omit"}}
	var p any = params
	for i, want := range []string{"a/1.txt", "a/2.txt", "a.txt", "终点.txt"} {
		state := "partial"
		if i == 3 {
			state = "completed"
		}
		q := query(t, a, "server_search", p, state)
		v := q.Result.(map[string]any)
		hits := v["matches"].([]map[string]any)
		if len(hits) != 1 || hits[0]["path"] != want || v["total_files"] != int64(i+1) || v["files_examined"] != 1 {
			t.Fatal(v)
		}
		p = q.Continuation
		if i == 3 && (v["excluded_directories"] != int64(1) || v["coverage_complete"] != false) {
			t.Fatal(v)
		}
	}
	first := query(t, a, "server_search", params, "partial").Continuation.(searchParams)
	other := Access{a.State, "wechat", "demo"}
	query(t, other, "server_search", first, "resource_changed")
	bad := first
	bad.Content = "miss"
	query(t, a, "server_search", bad, "resource_changed")
	bad = first
	bad.Cursor += "x"
	query(t, a, "server_search", bad, "resource_changed")
	writeSample(t, filepath.Join(root, "a", "new"), []byte("changed"))
	query(t, a, "server_search", first, "resource_changed")
	none := query(t, a, "server_search", map[string]any{"content": "miss", "max_files": 0, "page_bytes": 0}, "completed")
	if v := none.Result.(map[string]any); v["coverage_complete"] != true || v["total_files"] != int64(6) || v["total_matches"] != int64(0) {
		t.Fatal(v)
	}
}

func TestSearchInFlightChanges(t *testing.T) {
	a, root := searchWorkspace(t)
	file := filepath.Join(root, "test.txt")
	data := []byte(strings.Repeat("a", 2<<20))
	writeSample(t, file, data)
	p := map[string]any{"path": "test.txt", "content": "missing", "page_bytes": 17}
	first := query(t, a, "server_search", p, "partial")
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	data[0] = 'b'
	writeSample(t, file, data)
	if err = os.Chtimes(file, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	query(t, a, "server_search", first.Continuation, "resource_changed")
	delete(p, "page_bytes")
	w, err := a.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	req := request(a, "server_search", p)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	checks := 0
	_, out, more, err := w.query(ctx, req, func() error {
		checks++
		if checks == 4 {
			cancel()
		}
		return a.checkRevision(ctx, w.revision)
	})
	if !errors.Is(err, context.Canceled) || out != nil || more != nil {
		t.Fatal(err)
	}
	if r := a.Query(ctx, req); r.ErrorCode != "interrupted" || r.Result != nil {
		t.Fatal(r)
	}
	checks = 0
	_, out, more, err = w.query(t.Context(), req, func() error {
		checks++
		if checks == 4 {
			if err := a.Change("work", root, []string{"read"}, false); err != nil {
				t.Fatal(err)
			}
		}
		return a.checkRevision(t.Context(), w.revision)
	})
	if !errors.Is(err, tooltask.ErrChanged) || out != nil || more != nil {
		t.Fatal(err)
	}
	query(t, a, "server_search", p, "access_denied")
	if err := a.Change("work", root, []string{"read", "search"}, false); err != nil {
		t.Fatal(err)
	}
	query(t, a, "server_search", first.Continuation, "resource_changed")
}
