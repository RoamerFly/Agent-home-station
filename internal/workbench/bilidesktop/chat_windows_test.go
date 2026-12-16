package bilidesktop

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"wechat-bot/internal/workbench/biliplatform"
)

func TestChatDynamicCache(t *testing.T) {
	l := New(t.TempDir(), func() error { return nil })
	defer l.Close()
	if _, err := l.session(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.replace(account{MID: "101", Cookie: "SESSDATA=fixture-first; bili_jct=fixture-csrf"}); err != nil {
		t.Fatal(err)
	}
	a, err := l.session()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	l.client.Transport = fixtureTransport{func(string) {}, func() bool { return false }}
	const id = "9007199254740993"
	for _, action := range []string{"works", "detail", "comments"} {
		q := query{Action: action, Kind: "dynamic", MID: a.MID, Revision: a.Revision, Cache: "sync", Page: 1, Size: 20}
		if action != "works" {
			q.DynamicID = id
		}
		if _, err = l.execute(ctx, q); err != nil {
			t.Fatal(action, err)
		}
	}
	l.client.Transport = fixtureTransport{func(string) { t.Fatal("chat reached platform") }, func() bool { return true }}
	read := func(name, raw string, want ...string) {
		t.Helper()
		text, e := l.ChatRead(ctx, a.MID, a.Revision, name, json.RawMessage(raw))
		if e != nil || !json.Valid([]byte(text)) {
			t.Fatal(text, e)
		}
		for _, s := range want {
			if !strings.Contains(text, s) {
				t.Fatal(s, text)
			}
		}
		for _, s := range []string{"fixture-first", "fixture-csrf", "offset", "cursor", "image_keys", "media/", "https:"} {
			if strings.Contains(text, s) {
				t.Fatal("private field", s)
			}
		}
	}
	read("bilibili_dynamics", `{"page_size":7}`, "动态摘要101", `"more_on_platform":true`, `"page_size":7`)
	read("bilibili_dynamics", `{"dynamic_id":"9007199254740993"}`, "动态完整内容101", `"pictures":2`)
	read("bilibili_dynamic_comments", `{"dynamic_id":"9007199254740993"}`, "动态主评论")
	read("bilibili_dynamic_comments", `{"dynamic_id":"9007199254740993","root":"101","page_size":1}`, `"next_page":2`, `"returned":1`)
	read("bilibili_dynamic_comments", `{"dynamic_id":"9007199254740993","root":"101"}`, "动态楼中楼", "请看配图", `"has_image":true`)
	for _, raw := range []string{`{}`, `{"dynamic_id":"9007199254740993","cache_mode":"sync"}`, `{"dynamic_id":"9007199254740993","bvid":"BV1DEMO00001"}`, `{"dynamic_id":"9007199254740994"}`} {
		if _, e := l.ChatRead(ctx, a.MID, a.Revision, "bilibili_dynamic_comments", json.RawMessage(raw)); e == nil {
			t.Fatal(raw)
		}
	}
	if _, e := l.ChatRead(ctx, "202", a.Revision, "bilibili_dynamics", json.RawMessage(`{}`)); e == nil {
		t.Fatal("wrong account")
	}
}

func TestChatCacheScopeAndContinuation(t *testing.T) {
	l := New(t.TempDir(), func() error { return nil })
	defer l.Close()
	if _, e := l.session(); e != nil {
		t.Fatal(e)
	}
	l.client.Transport = fixtureTransport{func(string) { t.Error("unexpected platform call") }, func() bool { return true }}
	if _, err := l.replace(account{MID: "101", Cookie: "private-fixture"}); err != nil {
		t.Fatal(err)
	}
	a, err := l.session()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	db, err := l.open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var videos []work
	for i := 0; i < 27; i++ {
		videos = append(videos, work{WorkItem: biliplatform.WorkItem{ID: fmt.Sprintf("BV%010d", i), Title: fmt.Sprint(i), Text: strings.Repeat("甲", 650)}})
	}
	if _, err = l.cache(ctx, db, "101", "works", "", videos, true); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct{ mid, login, op, args string }{
		{"202", a.Revision, "bilibili_videos", "{}"},
		{"101", "stale", "bilibili_videos", "{}"},
		{"101", a.Revision, "bilibili_publish", "{}"},
		{"101", a.Revision, "bilibili_videos", `{"account":"202"}`},
		{"101", a.Revision, "bilibili_comments", `{"bvid":"BV0000000001","cache_mode":"sync"}`},
		{"101", a.Revision, "bilibili_comments", `{"bvid":"BV9999999999"}`},
		{"101", a.Revision, "bilibili_comments", `{"bvid":"BV0000000001","root":"../"}`},
	} {
		if _, e := l.ChatRead(ctx, bad.mid, bad.login, bad.op, json.RawMessage(bad.args)); e == nil {
			t.Fatal(bad.op, bad.args)
		}
	}
	for _, size := range []int{7, 50} {
		page, start, count := 1, 0, 0
		for count < len(videos) {
			raw, _ := json.Marshal(chatArgs{Page: page, Size: size, Start: start})
			text, e := l.ChatRead(ctx, a.MID, a.Revision, "bilibili_videos", raw)
			if e != nil || strings.Contains(text, "private-fixture") || strings.Contains(text, "media/") {
				t.Fatal("unsafe result", e)
			}
			var result struct {
				Items []biliplatform.WorkItem
				Total int
				Size  int `json:"page_size"`
				Next  int `json:"next_page"`
				Start int `json:"next_start"`
			}
			if e = json.Unmarshal([]byte(text), &result); e != nil || result.Total != len(videos) || result.Size != size || len(result.Items) == 0 {
				t.Fatal("page", e)
			}
			for _, item := range result.Items {
				if item.Title != fmt.Sprint(count) {
					t.Fatal("missing or duplicate item")
				}
				count++
			}
			if result.Start > 0 {
				if result.Start <= start {
					t.Fatal("invalid offset")
				}
				start = result.Start
			} else {
				page, start = result.Next, 0
			}
		}
	}
}
