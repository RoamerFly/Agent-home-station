package station

import (
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const biliOwnNav = `{"code":0,"data":{"isLogin":true,"mid":123,"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`

func ownBiliFixture(t *testing.T, route func(*http.Request) string) *biliWorkbench {
	t.Helper()
	b := &biliWorkbench{dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(b.dir, "session.json"), []byte(`{"Cookie":"SESSDATA=synthetic; bili_jct=synthetic"}`), 0600); err != nil {
		t.Fatal(err)
	}
	b.client = &http.Client{Transport: biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		raw := biliOwnNav
		if r.URL.Path != "/x/web-interface/nav" {
			raw = route(r)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})}
	return b
}

func TestBiliWorkbenchSessionRecovery(t *testing.T) {
	b := ownBiliFixture(t, func(*http.Request) string { t.Fatal("unexpected business request"); return "" })
	status := biliWorkbenchInput{Action: "status"}
	if _, err := b.execute(t.Context(), status); err != nil {
		t.Fatal(err)
	}
	saved := b.savedSession()
	if saved.MID != "123" || savedBiliMID(saved) != "123" {
		t.Fatal("online check did not restore legacy account")
	}
	if _, err := b.execute(t.Context(), biliWorkbenchInput{Action: "login", Cookie: saved.Cookie + "; DedeUserID=456"}); err == nil || b.savedSession() != saved {
		t.Fatal("mismatched import replaced the previous account")
	}
	b.client.Transport = biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/x/web-interface/nav" {
			t.Fatal("foreign business request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"isLogin":true,"mid":456}}`))}, nil
	})
	for _, action := range []string{"status", "works"} {
		if _, err := b.execute(t.Context(), biliWorkbenchInput{Action: action}); err == nil || b.savedSession() != saved {
			t.Fatal("account changed without explicit login")
		}
	}
	if _, err := b.execute(t.Context(), biliWorkbenchInput{Action: "login", Cookie: saved.Cookie + "; DedeUserID=456"}); err != nil || b.savedSession().MID != "456" {
		t.Fatal("explicit switch failed")
	}
}

func TestBiliWorkbenchOwnListsAndContinuation(t *testing.T) {
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/space/wbi/arc/search":
			q := r.URL.Query()
			if q.Get("mid") != "123" || q.Get("pn") != "2" || q.Get("ps") != "50" || q.Get("w_rid") == "" {
				t.Fatalf("wrong own-video query %v", q)
			}
			return `{"code":0,"data":{"page":{"count":120},"list":{"vlist":[{"mid":123,"bvid":"BV1GJ411x7h7","title":"我的视频"},{"mid":999,"bvid":"BV1xx411c7mD","title":"他人的视频"}]}}}`
		case "/x/polymer/web-dynamic/v1/feed/space":
			if r.URL.Query().Get("host_mid") != "123" || r.URL.Query().Get("offset") != "previous" {
				t.Fatal("wrong own dynamic cursor")
			}
			return `{"code":0,"data":{"has_more":true,"offset":"next","items":[{"id_str":"9007199254740993","modules":{"module_author":{"mid":123,"pub_ts":1700000000},"module_dynamic":{"desc":{"text":"我的动态"}}}},{"id_str":"9007199254740994","modules":{"module_author":{"mid":999}}}]}}`
		default:
			t.Fatalf("unexpected %s", r.URL.Path)
			return ""
		}
	})
	out, err := b.execute(t.Context(), biliWorkbenchInput{Action: "works", Kind: "video", Page: 2, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	page := out.(map[string]any)
	if len(page["items"].([]biliWorkItem)) != 1 || page["has_more"] != true || page["page_size"] != 50 {
		t.Fatalf("video page lost: %v", out)
	}
	out, err = b.execute(t.Context(), biliWorkbenchInput{Action: "works", Kind: "dynamic", Cursor: "previous"})
	if err != nil {
		t.Fatal(err)
	}
	page = out.(map[string]any)
	items := page["items"].([]biliWorkItem)
	if len(items) != 1 || items[0].DynamicID != "9007199254740993" || page["next_cursor"] != "next" {
		t.Fatalf("dynamic precision/cursor lost: %v", out)
	}
}

func TestBiliWorkbenchOnlyOwnContentAndComments(t *testing.T) {
	for _, kind := range []string{"video", "dynamic"} {
		t.Run(kind, func(t *testing.T) {
			for _, action := range []string{"video", "comments", "like", "reply"} {
				t.Run(action, func(t *testing.T) {
					writes := 0
					b := ownBiliFixture(t, func(r *http.Request) string {
						if r.Method == "POST" {
							writes++
							t.Fatal("foreign work reached write")
						}
						if kind == "video" {
							return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":999}}}`
						}
						return `{"code":0,"data":{"item":{"id_str":"9007199254740993","modules":{"module_author":{"mid":999}},"basic":{"comment_id_str":"42","comment_type":17}}}}`
					})
					_, err := b.execute(t.Context(), biliWorkbenchInput{Action: action, Kind: kind, BVID: "BV1GJ411x7h7", DynamicID: "9007199254740993", Root: "100", Message: "reply", RequestID: "foreign"})
					if err == nil || !strings.Contains(err.Error(), "不属于") || writes != 0 {
						t.Fatalf("foreign access: %v writes=%d", err, writes)
					}
				})
			}
		})
	}
}

func TestBiliWorkbenchDynamicCommentLikeTargetsWrapper(t *testing.T) {
	posts := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/polymer/web-dynamic/v1/detail":
			return `{"code":0,"data":{"item":{"id_str":"9007199254740993","modules":{"module_author":{"mid":123}},"basic":{"comment_id_str":"9007199254740997","comment_type":17},"orig":{"basic":{"comment_id_str":"42","comment_type":1},"modules":{"module_author":{"mid":999}}}}}}`
		case "/x/v2/reply/reply":
			if r.URL.Query().Get("oid") != "9007199254740997" || r.URL.Query().Get("type") != "17" {
				t.Fatal("read original instead of own wrapper")
			}
			return `{"code":0,"data":{"page":{"count":0},"root":{"rpid":9007199254740995,"oid":9007199254740997,"type":17,"root":0,"mid":901}}}`
		case "/x/v2/reply/action":
			posts++
			_ = r.ParseForm()
			if r.Form.Get("oid") != "9007199254740997" || r.Form.Get("rpid") != "9007199254740995" || r.Form.Get("action") != "1" || r.Form.Get("type") != "17" {
				t.Fatalf("wrong comment like %v", r.Form)
			}
			return `{"code":0,"data":{}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	in := biliWorkbenchInput{Action: "like", Kind: "dynamic", DynamicID: "9007199254740993", Root: "9007199254740995", Liked: true, RequestID: "own-like"}
	if _, err := b.execute(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if _, err := b.execute(t.Context(), in); err != nil || posts != 1 {
		t.Fatalf("replayed comment like: %d %v", posts, err)
	}
}

func TestBiliWorkbenchWrongCommentNeverPosts(t *testing.T) {
	b := ownBiliFixture(t, func(r *http.Request) string {
		if r.Method == "POST" {
			t.Fatal("mismatched comment posted")
		}
		if r.URL.Path == "/x/web-interface/view" {
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		}
		return `{"code":0,"data":{"root":{"rpid":100,"oid":99,"type":1,"root":0}}}`
	})
	out, err := b.execute(t.Context(), biliWorkbenchInput{Action: "like", BVID: "BV1GJ411x7h7", Root: "100", Liked: true, RequestID: "wrong-comment"})
	if err != nil || !strings.Contains(string(mustBiliJSON(out)), "不匹配") {
		t.Fatalf("mismatch missing: %v %v", out, err)
	}
}

func TestBiliWorkbenchManualReplyTargetsAnyVerifiedThreadMember(t *testing.T) {
	posts := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			if r.URL.Query().Get("ps") != "20" {
				t.Fatal("thread request must use the provider's page size")
			}
			return `{"code":0,"data":{"page":{"count":1},"root":{"rpid":100,"oid":42,"type":1,"root":0,"mid":999},
				"replies":[{"rpid":9007199254740993,"oid":42,"type":1,"root":100,"parent":100,"mid":888}]}}`
		case "/x/v2/reply/add":
			posts++
			_ = r.ParseForm()
			if r.Form.Get("root") != "100" || r.Form.Get("parent") != "9007199254740993" || r.Form.Get("message") != "合成手动回复" {
				t.Fatalf("incorrect platform target: %v", r.Form)
			}
			return `{"code":0,"data":{"reply":{"rpid":400,"member":{"avatar":"//i0.hdslb.com/bfs/face/f.png"}}}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	in := biliWorkbenchInput{Action: "reply", BVID: "BV1GJ411x7h7", Root: "100", Target: "9007199254740993",
		AccountMID: "123", Message: "合成手动回复", RequestID: "manual-thread"}
	for i := 0; i < 2; i++ {
		result, err := b.execute(t.Context(), in)
		if err != nil || biliMap(result)["state"] != "accepted" || !strings.Contains(string(mustBiliJSON(result)), biliCreatorAvatarRoute) {
			t.Fatalf("manual reply receipt: %v %v", result, err)
		}
	}
	in.RequestID, in.AccountMID = "manual-other-account", "333"
	if _, err := b.execute(t.Context(), in); err == nil {
		t.Fatal("stale account was accepted")
	}
	in.RequestID, in.AccountMID, in.expectedMID = "auto-foreign-parent", "", "123"
	if result, err := b.execute(t.Context(), in); err != nil || biliMap(result)["state"] == "accepted" || posts != 1 {
		t.Fatalf("automatic round wrote to a bystander's thread or repeated manual reply: %v %v %d", result, err, posts)
	}
}

func TestBiliThreadCanShowAcceptedReplyReceiptDuringListDelay(t *testing.T) {
	const posted = "9007199254740993"
	const root = `{"rpid":100,"oid":42,"type":1,"root":0,"mid":999,"rcount":1}`
	submitted, visible := false, false
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			if !submitted {
				return `{"code":0,"data":{"page":{"count":0},"root":{"rpid":100,"oid":42,"type":1,"root":0,"mid":999,"rcount":0},"replies":[]}}`
			}
			if visible {
				return `{"code":0,"data":{"page":{"count":1},"root":` + root + `,"replies":[{"rpid":` + posted + `,"root":100,"parent":100,"oid":42,"type":1,"mid":123,"content":{"message":"合成回复"}}]}}`
			}
			return `{"code":0,"data":{"root":` + root + `,"replies":null}}`
		case "/x/v2/reply/add":
			submitted = true
			return `{"code":0,"data":{"rpid":` + posted + `}}`
		case "/x/v2/reply/del":
			return `{"code":0,"data":{}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	ctx := t.Context()
	const work = "BV1GJ411x7h7"
	send := biliWorkbenchInput{Action: "reply", Kind: "video", BVID: work, Root: "100", Target: "100", RequestID: "receipt-reply", Message: "合成回复"}
	result, err := b.execute(ctx, send)
	if err != nil || biliMap(result)["state"] != "accepted" {
		t.Fatalf("send failed: %v %v", result, err)
	}
	post := biliMap(biliMap(biliMap(result)["result"])["reply"])
	if biliCommentID(post, "rpid") != posted || biliString(biliMap(post["content"])["message"]) != send.Message {
		t.Fatalf("accepted response did not fill sparse receipt: %+v", post)
	}

	reader := &biliWorkbench{dir: b.dir, client: b.client}
	read := biliWorkbenchInput{Action: "thread", Kind: "video", BVID: work, Root: "100"}
	result, err = reader.execute(ctx, read)
	cached, _ := biliMap(result)["local_replies"].([]map[string]any)
	if err != nil || len(cached) != 1 || biliCommentID(cached[0], "rpid") != posted {
		t.Fatalf("reopened workbench lost the accepted reply: %+v %v", result, err)
	}
	if foreign := reader.recentBiliThreadReplies(ctx, "321", work, read.Root, time.Now()); len(foreign) != 0 {
		t.Fatal("accepted reply visible to another account")
	}
	paused := &biliWorkbench{dir: b.dir, client: b.client, backoffLoaded: true,
		backoff: biliBackoff{Until: time.Now().Add(time.Minute), Status: http.StatusPreconditionFailed}}
	out, err := paused.execute(ctx, read)
	fallback, _ := biliMap(out)["local_replies"].([]map[string]any)
	if err != nil || len(fallback) != 1 || !strings.Contains(biliString(biliMap(out)["thread_warning"]), "HTTP 412") {
		t.Fatalf("comment backoff lost the accepted receipt: %+v %v", out, err)
	}
	read.Page = 2
	if out, err := reader.execute(ctx, read); err != nil || biliMap(out)["local_replies"] != nil {
		t.Fatalf("receipt repeated on a later page: %v %v", out, err)
	}

	read.Page, visible = 1, true
	if out, err := reader.execute(ctx, read); err != nil || biliMap(out)["local_replies"] != nil || len(biliMap(out)["replies"].([]any)) != 1 {
		t.Fatalf("authoritative thread did not supersede the receipt: %v %v", out, err)
	}
	deleteReply := biliWorkbenchInput{Action: "delete", Kind: "video", BVID: work, Root: "100", Target: posted, AccountMID: "123", RequestID: "receipt-delete"}
	if out, err := reader.execute(ctx, deleteReply); err != nil || biliMap(out)["state"] != "accepted" {
		t.Fatalf("delete failed: %v %v", out, err)
	}
	visible = false
	if out, err := reader.execute(ctx, read); err != nil || biliMap(out)["local_replies"] != nil {
		t.Fatalf("deleted reply resurrected from an older receipt: %v %v", out, err)
	}
}

func TestBiliWorkbenchReadFailureCanRetrySameOperation(t *testing.T) {
	reads, posts := 0, 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			reads++
			if reads == 1 {
				return `{"code":-509,"message":"合成读取暂不可用"}`
			}
			return `{"code":0,"data":{"page":{"count":0},"root":{"rpid":100,"oid":42,"type":1,"root":0,"mid":999}}}`
		case "/x/v2/reply/action":
			posts++
			return `{"code":0,"data":{}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	in := biliWorkbenchInput{Action: "like", BVID: "BV1GJ411x7h7", Root: "100", Target: "100", Liked: true, RequestID: "preflight-retry"}
	for _, want := range []string{"not_submitted", "accepted", "accepted"} {
		out, err := b.execute(t.Context(), in)
		if err != nil || biliMap(out)["state"] != want {
			t.Fatalf("wanted %q, got %v (%v)", want, out, err)
		}
	}
	if reads != 2 || posts != 1 {
		t.Fatalf("expected a retried read and a single write: reads=%d posts=%d", reads, posts)
	}
}

func TestBiliCommentBackoffHonorsRetryAfterAcrossRestart(t *testing.T) {
	calls := 0
	transport := biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path == "/x/v2/reply" {
			return &http.Response{StatusCode: 412, Header: http.Header{"Retry-After": {"240"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{}}`))}, nil
	})
	b := &biliWorkbench{dir: t.TempDir(), client: &http.Client{Transport: transport}}
	now := time.Now()
	if _, err := b.api(t.Context(), "/x/v2/reply", nil, "", false); err == nil {
		t.Fatal("platform rejection was ignored")
	}
	restored := &biliWorkbench{dir: b.dir, client: b.client}
	pause, active := restored.platformBackoff(now)
	if !active || pause.Status != 412 || pause.Until.Before(now.Add(4*time.Minute)) {
		t.Fatalf("platform wait was lost after restart: %+v", pause)
	}
	if _, err := restored.api(t.Context(), "/x/v2/reply/action", nil, "", true); err == nil || calls != 1 {
		t.Fatalf("write attempted during platform wait: calls=%d error=%v", calls, err)
	}
	if _, err := restored.api(t.Context(), "/x/web-interface/nav", nil, "", false); err != nil || calls != 2 {
		t.Fatalf("account verification was unexpectedly blocked: calls=%d error=%v", calls, err)
	}
}

func TestBiliWorkbenchWBISigning(t *testing.T) {
	nav := map[string]any{"wbi_img": map[string]any{"img_url": "https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png", "sub_url": "https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}
	q := url.Values{"mid": {"123"}, "keyword": {"a!b'c(d)e*f 中文"}}
	if err := biliSignSpace(q, nav, 1700000000); err != nil {
		t.Fatal(err)
	}
	expected := md5.Sum([]byte("keyword=abcdef+%E4%B8%AD%E6%96%87&mid=123&wts=1700000000" + "ea1db124af3c7062474693fa704f4ff8"))
	if q.Get("w_rid") != hex.EncodeToString(expected[:]) {
		t.Fatalf("WBI signature mismatch: %v", q)
	}
}

func TestBiliWorkbenchPublicListProvidesCoverAndCommentTarget(t *testing.T) {
	const id = "BV1GJ411x7h7"
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/space/wbi/arc/search":
			return `{"code":0,"data":{"page":{"count":1},"list":{"vlist":[{"mid":123,"aid":9007199254740993,"bvid":"BV1GJ411x7h7","title":"公开作品","description":"作品简介","pic":"//i2.hdslb.com/bfs/archive/fixture.jpg"}]}}}`
		case "/x/v2/reply", "/x/v2/reply/reply":
			if r.URL.Query().Get("oid") != "9007199254740993" || r.URL.Query().Get("type") != "1" {
				t.Fatalf("wrong verified comment target: %v", r.URL.Query())
			}
			return `{"code":0,"data":{"page":{"count":1},"replies":[{"content":{"pictures":[{"img_src":"//i2.hdslb.com/bfs/new_dyn/comment.jpg"},{"img_src":"https://i2.hdslb.com.evil.test/bfs/new_dyn/not-allowed.jpg"}]}}]}}`
		default:
			t.Fatalf("unexpected request outside the account catalog and comment list: %s", r.URL.Path)
			return ""
		}
	})
	var newest string
	b.onLatestWork = func(_, mid, id string) {
		if mid != "123" {
			t.Fatalf("unexpected discovery account %q", mid)
		}
		newest = id
	}
	page, err := b.execute(t.Context(), biliWorkbenchInput{Action: "works"})
	if err != nil {
		t.Fatal(err)
	}
	items := page.(map[string]any)["items"].([]biliWorkItem)
	if len(items) != 1 || items[0].Text != "作品简介" || newest != id {
		t.Fatalf("incorrect public work summary: %v", items)
	}
	cover, err := b.creatorMediaSources(t.Context(), id, "cover")
	if err != nil || len(cover) != 1 || cover[0].String() != "https://i2.hdslb.com/bfs/archive/fixture.jpg" {
		t.Fatalf("incorrect catalog cover: %v %v", cover, err)
	}
	for _, action := range []string{"comments", "thread"} {
		out, err := b.execute(t.Context(), biliWorkbenchInput{Action: action, BVID: id, Root: "100"})
		if err != nil {
			t.Fatal(err)
		}
		row := biliMap(out)["replies"].([]any)[0]
		images, _ := biliMap(biliMap(row)["content"])["image_urls"].([]string)
		want := biliCreatorCommentImageRoute + "?image=" + url.QueryEscape("https://i2.hdslb.com/bfs/new_dyn/comment.jpg")
		if len(images) != 1 || images[0] != want {
			t.Fatalf("%s comment image URLs: %v", action, images)
		}
	}
	for _, raw := range []string{"https://hdslb.com.evil.test/bfs/archive/a.jpg", "https://i2.hdslb.com:8443/bfs/archive/a.jpg", "file:///bfs/archive/a.jpg"} {
		if _, err := biliCreatorCoverURL(raw); err == nil {
			t.Fatalf("unexpected cover URL: %s", raw)
		}
	}
}

func TestBiliVideoUsesVerifiedBackupsWithRange(t *testing.T) {
	b := &biliWorkbench{dir: t.TempDir()}
	mediaRequests := 0
	b.client = &http.Client{Transport: biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Hostname() {
		case "api.bilibili.com":
			body := `{"code":0,"data":{"durl":[{"url":"https://peer.example.test:4483/video","backup_url":[
"https://first.bilivideo.com/video","https://first.bilivideo.com/video","https://second.bilivideo.com/video",
"https://edge.bilivideo.com.foreign.test/video"]}]}}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		case "first.bilivideo.com":
			mediaRequests++
			return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
		case "second.bilivideo.com":
			mediaRequests++
			if r.Header.Get("Range") != "bytes=0-511" || r.Header.Get("Cookie") != "" {
				t.Fatalf("unexpected media request headers: %v", r.Header)
			}
			return &http.Response{StatusCode: http.StatusPartialContent, Body: http.NoBody, Header: http.Header{
				"Content-Type": {"video/mp4"}, "Content-Range": {"bytes 0-511/1024"},
			}}, nil
		default:
			t.Fatalf("unverified source reached transport: %s", r.URL.Host)
			return nil, nil
		}
	})}
	sources, err := b.verifiedVideoSources(t.Context(), "BV1GJ411x7h7", "synthetic", biliOwnContent{Data: map[string]any{"cid": "42"}})
	if err != nil || len(sources) != 2 {
		t.Fatalf("backup resolution: %v %v", sources, err)
	}
	result, err := b.openCreatorVideo(t.Context(), sources, "bytes=0-511")
	if err != nil {
		t.Fatal(err)
	}
	defer result.Body.Close()
	if result.StatusCode != http.StatusPartialContent || mediaRequests != 2 {
		t.Fatalf("backup was not used: %d requests, status %d", mediaRequests, result.StatusCode)
	}
}

func TestBiliCommentSortUsesPlatformPagination(t *testing.T) {
	for _, tc := range []struct{ sort, code string }{{"hot", "1"}, {"time", "0"}} {
		t.Run(tc.sort, func(t *testing.T) {
			b := ownBiliFixture(t, func(r *http.Request) string {
				switch r.URL.Path {
				case "/x/web-interface/view":
					return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
				case "/x/v2/reply":
					q := r.URL.Query()
					if q.Get("sort") != tc.code || q.Get("pn") != "2" {
						t.Fatalf("wrong comment sort or page: %v", q)
					}
					return `{"code":0,"data":{"replies":[]}}`
				default:
					t.Fatalf("unexpected request %s", r.URL.Path)
					return ""
				}
			})
			if _, err := b.execute(t.Context(), biliWorkbenchInput{Action: "comments", Kind: "video", BVID: "BV1GJ411x7h7", Sort: tc.sort, Page: 2}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBiliDeleteOwnWorkCommentVerifiesThreadAndKeepsReceipt(t *testing.T) {
	writes := 0
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":1},"root":{"rpid":10,"oid":42,"type":1,"root":0,"mid":555},"replies":[
{"rpid":11,"oid":42,"type":1,"root":10,"parent":10,"mid":999}]}}`
		case "/x/v2/reply/del":
			_ = r.ParseForm()
			if r.Form.Get("oid") != "42" || r.Form.Get("type") != "1" || r.Form.Get("rpid") != "11" || r.Form.Get("csrf") == "" {
				t.Fatalf("invalid delete request %v", r.Form)
			}
			writes++
			return `{"code":0,"data":{}}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return ""
		}
	})
	input := biliWorkbenchInput{Action: "delete", Kind: "video", BVID: "BV1GJ411x7h7", Root: "10", Target: "99", AccountMID: "123", RequestID: "bad-del"}
	if out, err := b.execute(t.Context(), input); err != nil || biliMap(out)["state"] != "not_submitted" || writes != 0 {
		t.Fatalf("wrong-target delete reached the platform: %v %v", out, err)
	}
	input.Target, input.RequestID = "11", "confirmed-del"
	for i := 0; i < 2; i++ {
		if out, err := b.execute(t.Context(), input); err != nil || biliMap(out)["state"] != "accepted" {
			t.Fatalf("missing delete receipt: %v %v", out, err)
		}
	}
	if writes != 1 {
		t.Fatalf("delete writes = %d", writes)
	}
}
