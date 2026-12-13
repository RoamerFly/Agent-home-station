package bilidesktop

import (
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Used by Go tests and by the test-only desktop overlay. No network fallback.
type fixtureTransport struct {
	Record func(string)
	Fail   func() bool
}

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "GET" || (r.URL.Host != "api.bilibili.com" && r.URL.Host != "passport.bilibili.com") {
		return nil, fmt.Errorf("unexpected platform request")
	}
	f.Record(r.URL.Path)
	header := make(http.Header)
	raw := ""
	q := r.URL.Query()
	mid := "101"
	if strings.Contains(r.Header.Get("Cookie"), "fixture-second") {
		mid = "202"
	}
	switch r.URL.Path {
	case "/x/passport-login/web/qrcode/generate":
		raw = `{"code":0,"data":{"url":"https://passport.bilibili.com/fixture","qrcode_key":"synthetic-only"}}`
	case "/x/passport-login/web/qrcode/poll":
		raw = `{"code":0,"data":{"code":0}}`
		header.Add("Set-Cookie", "SESSDATA=fixture-first; Domain=.bilibili.com; Path=/; Secure; HttpOnly")
		header.Add("Set-Cookie", "bili_jct=fixture-csrf; Domain=.bilibili.com; Path=/; Secure")
	case "/x/web-interface/nav":
		if r.Header.Get("Cookie") == "" {
			return nil, fmt.Errorf("missing synthetic account")
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"isLogin":true,"mid":%s,"uname":"合成作者%s","wbi_img":{"img_url":"https://example.invalid/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.png","sub_url":"https://example.invalid/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.png"}}}`, mid, mid)
	case "/x/space/wbi/arc/search":
		if q.Get("mid") != mid || q.Get("w_rid") == "" {
			return nil, fmt.Errorf("invalid space query")
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"page":{"count":1},"list":{"vlist":[{"mid":%s,"aid":777,"bvid":"BV1DEMO00001","title":"本机作品%s","created":1770451200}]}}}`, mid, mid)
		if f.Fail() {
			raw = `{"code":0,"data":{"page":{"count":2},"list":{"vlist":[]}}}`
		}
	case "/x/v2/reply":
		if q.Get("oid") != "777" {
			return nil, fmt.Errorf("unexpected work")
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"page":{"count":1},"replies":[{"oid":777,"type":1,"rpid":101,"root":0,"rcount":1,"like":2,"member":{"uname":"山间"},"content":{"message":"主评论%s"}}]}}`, mid)
	case "/x/v2/reply/reply":
		if q.Get("root") != "101" {
			return nil, fmt.Errorf("unexpected root")
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"root":{"rpid":101,"oid":777,"type":1,"root":0},"page":{"count":1},"replies":[{"oid":777,"type":1,"rpid":102,"root":101,"parent":101,"member":{"uname":"作者"},"content":{"message":"楼中楼%s"}}]}}`, mid)
		if f.Fail() {
			raw = `{"code":12006}`
		}
	default:
		return nil, fmt.Errorf("unexpected endpoint")
	}
	return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(raw))}, nil
}
