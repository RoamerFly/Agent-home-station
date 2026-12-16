package biliplatform

import (
	"context"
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

func TestCommentSubmitReservationAndReceipt(t *testing.T) {
	w := CommentWrite{Action: "reply", Root: "10", OID: "11", Type: "1", Message: "test"}
	reserved, posted := 0, 0
	reserve := func() error { reserved++; return nil }
	post := func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
		posted++
		if reserved != posted || q.Get("parent") != "10" || path != ReplyAdd {
			t.Fatal("invalid reservation or target")
		}
		return map[string]any{"rpid_str": "9007199254740999"}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := w.Submit(ctx, nil, false, "token", "12", reserve, post); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := w.Submit(t.Context(), nil, true, "token", "12", reserve, post); err != nil {
		t.Fatal(err)
	}
	denied := errors.New("account changed")
	if _, err := w.Submit(t.Context(), nil, false, "token", "12", func() error { return denied }, post); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	if reserved != 0 || posted != 0 {
		t.Fatal(reserved, posted)
	}
	r, err := w.Submit(t.Context(), nil, false, "token", "12", reserve, post)
	if err != nil || posted != 1 || ID(biliMap(r["reply"]), "rpid") != "9007199254740999" {
		t.Fatal(r, err)
	}
}
