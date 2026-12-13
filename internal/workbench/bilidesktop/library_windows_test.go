package bilidesktop

import (
	"context"
	"encoding/json"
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
	if len(run(q)["items"].([]work)) != 1 {
		t.Fatal("missing works")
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
	second := run(query{Action: "login", Cookie: "SESSDATA=fixture-second; bili_jct=fixture-csrf", Revision: rev})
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
		if e != nil || strings.Contains(string(raw), "fixture-") || strings.Contains(string(raw), "主评论101") {
			t.Fatal("missing or unprotected storage", name)
		}
	}
}
