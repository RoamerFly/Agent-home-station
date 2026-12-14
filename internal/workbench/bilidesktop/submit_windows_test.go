package bilidesktop

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"wechat-bot/internal/workbench/bilibili"
)

type replyTransport func(*http.Request) (*http.Response, error)

func (f replyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLiveTargetAndReceipts(t *testing.T) {
	l := New(t.TempDir(), func() error { return nil })
	defer l.Close()
	basic := fixtureTransport{func(string) {}, func() bool { return false }}
	l.client.Transport = basic
	start, err := l.execute(t.Context(), query{Action: "login_begin"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.execute(t.Context(), query{Action: "login_poll", LoginID: start.(map[string]any)["login_id"].(string)})
	if err != nil {
		t.Fatal(err)
	}
	a, err := l.session()
	if err != nil {
		t.Fatal(err)
	}
	const root = `{"rpid":101,"oid":777,"type":1,"root":0,"mid":302,"content":{"message":"first"}}`
	const thread = `{"code":0,"data":{"root":` + root + `,"page":{"count":0},"replies":[]}}`
	const answered = `{"code":0,"data":{"root":` + root + `,"page":{"count":1},"replies":[{"oid":777,"type":1,"rpid":202,"root":101,"parent":101,"mid":101}]}}`
	snap := bilibili.Snapshot{Checked: 1, Roots: []map[string]any{{"rpid": "101", "mid": "302", "content": map[string]any{"message": "first"}}}}
	set, err := snap.Review(a.MID)
	if err != nil || len(set.Items) != 1 {
		t.Fatal(err)
	}
	in := bilibili.Submission{MID: a.MID, Login: a.Revision, AID: "777", Work: "BV1DEMO00001", Root: "101", ID: "101", Text: "reply", Identity: set.Items[0].Identity}
	raw := thread
	code := 200
	body := `{"code":0,"data":{"rpid":888}}`
	posts, reserved, total := 0, 0, 0
	l.client.Transport = replyTransport(func(r *http.Request) (*http.Response, error) {
		total++
		response := func(code int, text string) *http.Response {
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(text)), Header: http.Header{"Retry-After": {"180"}}}
		}
		if r.Method == "POST" {
			if in.Operation != "" {
				if r.URL.Path != "/x/v2/reply/action" || r.ParseForm() != nil || r.PostForm.Get("rpid") != "101" || r.PostForm.Get("action") != "1" || r.PostForm.Has("message") {
					t.Fatal("incorrect reaction request")
				}
			}
			if in.Manual && (r.ParseForm() != nil || r.PostForm.Get("root") != "101" || r.PostForm.Get("parent") != "202" || r.PostForm.Get("message") != "reply") {
				t.Fatal("manual reply sent to wrong parent")
			}
			posts++
			if reserved != posts {
				t.Fatal("POST without durable reservation")
			}
			return response(code, body), nil
		}
		if r.URL.Path == "/x/v2/reply/reply" {
			return response(200, raw), nil
		}
		return basic.RoundTrip(r)
	})
	check := func(state string, want int) {
		t.Helper()
		out := l.Submit(t.Context(), in, func() error { reserved++; return nil })
		if out.State != state || reserved != want || posts != want {
			t.Fatal(out, reserved, posts)
		}
	}
	raw = strings.Replace(thread, `"message":"first"`, `"message":"first","pictures":[{"img_src":"https://cover.hdslb.com/bfs/new.png"}]`, 1)
	check("unavailable", 0)
	raw = strings.Replace(thread, "first", "changed", 1)
	check("unavailable", 0)
	raw = answered
	check("unavailable", 0)
	raw = strings.Replace(thread, `"count":0`, `"count":1`, 1)
	check("not_submitted", 0)
	raw = thread
	check("accepted", 1)
	body = `{"code":0,"data":{"rpid":999,"reply":{"parent":987}}}`
	check("uncertain", 2)
	body = `{"code":0,"data":{}}`
	check("uncertain", 3)
	body = `{"code":12006}`
	check("unavailable", 4)
	in.Operation = bilibili.Like
	// Missing state and changed authors cannot be silently treated as unliked.
	check("unavailable", 4)
	raw = strings.Replace(thread, `"mid":302`, `"mid":303,"action":0`, 1)
	check("unavailable", 4)
	raw = strings.Replace(thread, `"mid":302`, `"mid":302,"action":1`, 1)
	check("matched", 4)
	raw = strings.Replace(answered, `"mid":302`, `"mid":302,"action":0`, 1)
	body = `{"code":0,"data":null}`
	check("accepted", 5)
	body = `{"code":0,"data":{"action":0}}`
	check("uncertain", 6)
	body = `{"code":0,"data":{"rpid":103}}`
	check("uncertain", 7)
	in.Operation = ""
	in.ID = "202"
	snap.Threads = map[string][]map[string]any{"101": {{"rpid": "202", "mid": "333", "parent": "101", "root": "101", "content": map[string]any{"message": "guest"}}}}
	set, err = snap.Review(a.MID)
	if err != nil || len(set.Items) != 1 || set.Targets["202"].Identity == "" {
		t.Fatal("invalid fixture", err)
	}
	in.Identity = set.Targets["202"].Identity
	raw = strings.Replace(answered, `"mid":101`, `"mid":333,"content":{"message":"guest"}`, 1)
	check("unavailable", 7)
	in.Manual = true
	third := raw
	raw = strings.Replace(third, "guest", "changed", 1)
	check("unavailable", 7)
	raw = strings.Replace(strings.Replace(third, `"count":1`, `"count":2`, 1), `]}}`, `,{"oid":777,"type":1,"rpid":203,"root":101,"parent":202,"mid":101,"content":{"message":"reply"}}]}}`, 1)
	check("matched", 7)
	raw = third
	body = `{"code":0,"data":{"rpid":888}}`
	check("accepted", 8)
	code = 429
	check("not_submitted", 9)
	before := total
	check("not_submitted", 9)
	if total != before {
		t.Fatal("rate limit ignored")
	}
}
