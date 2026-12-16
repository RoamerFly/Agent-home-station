package biliplatform

import (
	"context"
	"encoding/json"
	"net/url"
	"testing"
)

func TestAccountIdentity(t *testing.T) {
	const mid = "9007199254740993"
	const raw = "SESSDATA=fixture==; bili_jct=fixture; DedeUserID=" + mid
	cookie, err := LoginCookie(raw)
	if err != nil || cookie != raw || CSRF(cookie) != "fixture" {
		t.Fatal("cookie parsing")
	}
	for _, v := range []string{raw + "; DedeUserID=7", raw + "; bili_jct=other", raw + "\r\n", "SESSDATA=only"} {
		if _, err := LoginCookie(v); err == nil {
			t.Fatal("ambiguous or incomplete login accepted")
		}
	}
	if id, err := SavedMID(cookie, ""); id != mid || err != nil {
		t.Fatal("legacy account")
	}
	if id, err := SavedMID(cookie, "7"); id != "" || err != ErrIdentity {
		t.Fatal("foreign cache selected")
	}
	nav := map[string]any{"isLogin": true, "mid": json.Number(mid), "mid_str": mid}
	get := func(context.Context, string, url.Values) (map[string]any, error) { return nav, nil }
	p, err := FetchProfile(t.Context(), get, cookie, "")
	if err != nil || p.MID != mid {
		t.Fatal("lost account precision")
	}
	for _, v := range []any{nil, "0", "7", "1e3", float64(7)} {
		nav["mid"] = v
		if _, err := FetchProfile(t.Context(), get, cookie, ""); err != ErrIdentity {
			t.Fatal("invalid account accepted")
		}
	}
	nav["mid"] = mid
	nav["mid_str"] = "7"
	if _, err := FetchProfile(t.Context(), get, cookie, mid); err != ErrIdentity {
		t.Fatal("conflicting UID aliases")
	}
	nav["isLogin"] = false
	if _, err := FetchProfile(t.Context(), get, cookie, mid); err != ErrSignedOut {
		t.Fatal("expired session accepted")
	}
}
