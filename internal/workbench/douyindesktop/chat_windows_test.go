package douyindesktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestChatOnlyLocalAccount(t *testing.T) {
	l, e := New(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	// No browser operations are installed. Any attempt to refresh would panic.
	l.web = browser{}
	if len(l.ChatTools()) != 0 {
		t.Fatal("guest tools")
	}
	const owner = "private-owner"
	l.session = session{Account: owner, Revision: "one"}
	var c catalog
	if c.add(fixturePage("fixture", 0), true) != nil || c.add(fixturePage("fixture", 1), false) != nil || l.save(cacheName(owner), c) != nil {
		t.Fatal("catalog")
	}
	const id = "7181234567890123456"
	const comments = `{"work_id":"7181234567890123456"}`
	read := func(name, body string) string {
		t.Helper()
		reply, e := l.ChatRead(t.Context(), owner, l.session.Revision, name, json.RawMessage(body))
		if e != nil || !json.Valid([]byte(reply)) || strings.Contains(reply, owner) || strings.Contains(reply, "不可见") || strings.Contains(reply, "synthetic-private") {
			t.Fatal(reply, e)
		}
		return reply
	}
	if len(l.ChatTools()) != 1 {
		t.Fatal("unexpected tools")
	}
	if _, e := l.ChatRead(t.Context(), owner, "one", "douyin_comments", json.RawMessage(comments)); e == nil {
		t.Fatal("unapproved comments")
	}
	if s := read("douyin_works", `{"page":2,"page_size":1}`); !strings.Contains(s, "山间图文") || !strings.Contains(s, `"complete":true`) {
		t.Fatal(s)
	}
	l.session.Comments, l.session.Revision = true, "two"
	if len(l.ChatTools()) != 2 {
		t.Fatal("missing tools")
	}
	if s := read("douyin_comments", comments); !strings.Contains(s, `"not_synced":true`) {
		t.Fatal(s)
	}
	pages := thread{map[string]commentPage{
		"":   {Items: []comment{{ID: "11", Proof: "synthetic-private-proof", Text: "第一页", HasReplies: true}}, Next: "11"},
		"11": {Items: []comment{{ID: "12", Text: "第二页"}}, Complete: true},
		"13": {Items: []comment{{ID: "14", Text: "不可见"}}, Complete: true},
	}}
	if l.save(l.threadName(id, ""), pages) != nil {
		t.Fatal("comments")
	}
	if s := read("douyin_comments", `{"work_id":"7181234567890123456","page_size":1}`); !strings.Contains(s, `"next_page":2`) || strings.Contains(s, "第二页") {
		t.Fatal(s)
	}
	if s := read("douyin_comments", comments); !strings.Contains(s, "第二页") || !strings.Contains(s, `"total":2`) {
		t.Fatal(s)
	}
	for _, v := range [][4]string{
		{owner, "one", "douyin_comments", comments}, {"other", "two", "douyin_comments", comments},
		{owner, "two", "douyin_comments", `{"work_id":"7191234567890123456"}`},
		{owner, "two", "douyin_comments", `{"work_id":"7181234567890123456","root":"14"}`},
		{owner, "two", "douyin_comments", `{"work_id":"7181234567890123456","cache_mode":"sync"}`},
		{owner, "two", "bilibili_comments", comments}, {owner, "two", "douyin_works", `{"page_size":0}`},
		{owner, "two", "douyin_works", `{"account":"other"}`}, {owner, "two", "douyin_works", `{"start":20}`},
	} {
		if _, err := l.ChatRead(t.Context(), v[0], v[1], v[2], json.RawMessage(v[3])); err == nil {
			t.Fatal("invalid query", v)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := l.ChatRead(ctx, owner, "two", "douyin_works", json.RawMessage("{}")); e != context.Canceled {
		t.Fatal(e)
	}
}

func TestChatContinuation(t *testing.T) {
	rows := []string{strings.Repeat("a", 20000), strings.Repeat("b", 20000), "third"}
	for start := range 2 {
		s, e := chatPage(t.Context(), chatArgs{Page: 1, Size: 2, Start: start}, map[string]any{}, rows)
		var out struct {
			Items     []string
			NextPage  int `json:"next_page"`
			NextStart int `json:"next_start"`
		}
		if e != nil || json.Unmarshal([]byte(s), &out) != nil || len(out.Items) != 1 || out.Items[0] != rows[start] || out.NextPage != 2*start || out.NextStart != 1-start {
			t.Fatal(start, e)
		}
	}
}
