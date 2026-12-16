package biliplatform

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

var (
	ErrSignedOut  = errors.New("B 站登录状态无效，请重新连接")
	ErrIdentity   = errors.New("B 站账号与登录凭据不一致，请重新连接")
	errCredential = errors.New("请使用含 SESSDATA 和 bili_jct 的有效 B 站登录凭据")
)

// Only interpret the identity and write credentials. Preserve the original
// header for the platform, including unrelated browser cookies.
func credentials(cookie string) (map[string]string, error) {
	if cookie == "" || strings.ContainsAny(cookie, "\r\n") {
		return nil, errCredential
	}
	fields := make(map[string]string, 3)
	for part := range strings.SplitSeq(cookie, ";") {
		part = strings.TrimSpace(part)
		k, _, _ := strings.Cut(part, "=")
		switch strings.TrimSpace(k) {
		case "DedeUserID", "SESSDATA", "bili_jct":
			pair, err := http.ParseCookie(part)
			if err != nil || len(pair) != 1 || k != strings.TrimSpace(k) || pair[0].Name != k || pair[0].Value == "" || fields[k] != "" {
				return nil, errCredential
			}
			fields[k] = pair[0].Value
		}
	}
	return fields, nil
}

func LoginCookie(raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return "", errCredential
	}
	cookie := strings.TrimSpace(raw)
	if len(cookie) > 16000 {
		return "", errCredential
	}
	fields, err := credentials(cookie)
	if err != nil || fields["SESSDATA"] == "" || fields["bili_jct"] == "" {
		return "", errCredential
	}
	return cookie, nil
}

func CSRF(cookie string) string {
	fields, _ := credentials(cookie)
	return fields["bili_jct"]
}

// SavedMID selects a local cache only. Legacy sessions may lack the saved
// MID, but a conflicting cookie must never select another account's cache.
func SavedMID(cookie, saved string) (string, error) {
	fields, err := credentials(cookie)
	if err != nil {
		return "", err
	}
	hint := fields["DedeUserID"]
	if saved == "" {
		saved = hint
	}
	if saved != "" && (!biliInteger.MatchString(saved) || hint != "" && hint != saved) {
		return "", ErrIdentity
	}
	return saved, nil
}

type Profile struct {
	MID, Name, Avatar string
	Nav               map[string]any
}

// FetchProfile uses the caller's own transport and session. Only an explicit
// login or a legacy session can omit the previously verified account ID.
func FetchProfile(ctx context.Context, get Get, cookie, saved string) (Profile, error) {
	expected, err := SavedMID(cookie, saved)
	if err != nil {
		return Profile{}, err
	}
	nav, err := get(ctx, "/x/web-interface/nav", nil)
	if err != nil {
		return Profile{}, err
	}
	if nav["isLogin"] != true {
		return Profile{}, ErrSignedOut
	}
	mid := biliString(nav["mid"])
	if !biliInteger.MatchString(mid) || !matches(nav, "mid", mid) || expected != "" && mid != expected {
		return Profile{}, ErrIdentity
	}
	return Profile{MID: mid, Name: biliString(nav["uname"]), Avatar: biliString(nav["face"]), Nav: nav}, nil
}
