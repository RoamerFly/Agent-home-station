package biliplatform

import (
	"errors"
	"net/url"
	"testing"
)

func TestCommentWriteForms(t *testing.T) {
	const id = "9007199254740999"
	w := CommentWrite{Action: "reply", OID: id, Type: "17", Root: "102", Target: "103", Message: "中文 + & #", Liked: true}
	path, q, err := w.Form("fixture")
	if err != nil || path != ReplyAdd || len(q) != 8 || q.Get("message") != w.Message || q.Get("root") != "102" || q.Get("parent") != "103" || q.Get("oid") != id || q.Get("type") != "17" || q.Get("csrf") != "fixture" || q.Get("csrf_token") != "fixture" || q.Get("plat") != "1" {
		t.Fatal("reply", q, err)
	}
	for _, tc := range []struct {
		action, path, flag string
		liked              bool
	}{{"like", ReplyAction, "1", true}, {"like", ReplyAction, "0", false}, {"delete", ReplyDelete, "", false}} {
		w.Action, w.Liked = tc.action, tc.liked
		path, q, err = w.Form("fixture")
		if err != nil || path != tc.path || q.Get("action") != tc.flag || q.Get("rpid") != "103" || q.Has("parent") || q.Has("message") || q.Has("root") || q.Has("plat") || q.Get("type") != "17" || q.Get("oid") != id || q.Get("csrf_token") != "fixture" {
			t.Fatal("unexpected mutation fields", q, err)
		}
		if _, err := verifyReceipt(path, q, "33", map[string]any{"rpid": "103", "type": "1"}); !errors.Is(err, ErrUnverified) {
			t.Fatal("conflicting object type", err)
		}
		if _, err := verifyReceipt(path, q, "33", map[string]any{"rpid": "103", "type_str": "17", "oid": id}); err != nil {
			t.Fatal(err)
		}
	}
	if MatchReaction("", false) || MatchReaction("2", false) || !MatchReaction("0", false) || !MatchReaction("1", true) {
		t.Fatal("incorrect live reaction")
	}
	for _, tc := range []struct{ action, id, message, token string }{{"delete", "", "", "csrf"}, {"reply", "103", "  ", "csrf"}, {"unknown", "103", "text", "csrf"}, {"like", "103", "", ""}} {
		w.Action, w.Target, w.Message = tc.action, tc.id, tc.message
		if _, q, err = w.Form(tc.token); err == nil || q != nil {
			t.Fatal("should fail before reservation", tc)
		}
	}
	if q := CleanupBlockForm("205", "fixture"); q.Encode() != (url.Values{"fid": {"205"}, "act": {"5"}, "re_src": {"11"}, "csrf": {"fixture"}}).Encode() {
		t.Fatal("relationship form", q)
	}
}
