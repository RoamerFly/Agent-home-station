package bilidesktop

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// Synthetic transport used only in the test overlay. Never forward to a real host.
type cleanupTransport struct {
	fixtureTransport
	mu      sync.Mutex
	removed map[string]bool
	mode    string
}

func (f *cleanupTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removed == nil {
		f.removed = map[string]bool{}
	}
	response := func(text string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(text))}, nil
	}
	path := r.URL.Path
	q := r.URL.Query()
	if r.URL.Host != "api.bilibili.com" {
		return f.fixtureTransport.RoundTrip(r)
	}
	if path == "/x/web-interface/view" && f.mode == "foreign" {
		return response(`{"code":0,"data":{"bvid":"BV1DEMO00001","aid":777,"owner":{"mid":999}}}`)
	}
	if path == "/x/v2/reply/del" || path == "/x/relation/modify" {
		if r.Method != "POST" || r.ParseForm() != nil || r.PostForm.Get("csrf") != "fixture-csrf" || !strings.Contains(r.Header.Get("Cookie"), "fixture-first") {
			return nil, fmt.Errorf("credentials")
		}
		if path == "/x/relation/modify" {
			if r.PostForm.Get("act") != "5" || r.PostForm.Get("fid") != "302" {
				return nil, fmt.Errorf("block target")
			}
			f.Record("BLOCK 302")
		} else {
			if r.PostForm.Get("oid") != "777" || r.PostForm.Get("type") != "1" {
				return nil, fmt.Errorf("comment target")
			}
			target := r.PostForm.Get("rpid")
			f.Record("REMOVE " + target)
			if f.mode == "lost" {
				return nil, io.ErrUnexpectedEOF
			}
			if f.mode == "slow" {
				return &http.Response{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			if f.mode != "retained" {
				f.removed[target] = true
			}
		}
		return response(`{"code":0,"data":null}`)
	}
	if path == "/x/space/wbi/acc/relation" {
		uid := q.Get("mid")
		if q.Get("w_rid") == "" {
			return nil, fmt.Errorf("unsigned relation")
		}
		f.Record("RELATION " + uid)
		outgoing, reverse := 0, 0
		if uid == "302" && f.mode != "unmarked" && !(f.mode == "changed" && f.removed["201"]) {
			reverse = 128
		}
		if uid == "303" {
			outgoing = 128
		}
		return response(fmt.Sprintf(`{"code":0,"data":{"relation":{"mid":%s,"attribute":%d},"be_relation":{"mid":101,"attribute":%d}}}`, uid, outgoing, reverse))
	}
	if path != "/x/v2/reply" && path != "/x/v2/reply/reply" {
		return f.fixtureTransport.RoundTrip(r)
	}
	if q.Get("oid") != "777" {
		return nil, fmt.Errorf("wrong aid")
	}
	f.Record(path)
	row := func(id, uid, root, n int, name, body string) string {
		return fmt.Sprintf(`{"rpid":%d,"mid":%d,"oid":777,"type":1,"root":%d,"parent":%d,"ctime":1770451200,"rcount":%d,"member":{"uname":"%s"},"content":{"message":"%s"}}`, id, uid, root, root, n, name, body)
	}
	var roots []string
	child := row(204, 101, 202, 0, "作者", "保留的楼中楼")
	for _, id := range []string{"201", "202", "203", "205"} {
		if f.removed[id] {
			continue
		}
		var main, children string
		count := 0
		switch id {
		case "201":
			uid := 302
			if f.mode == "author" && path == "/x/v2/reply/reply" {
				uid = 999
			}
			if f.mode == "children" {
				count = 1
				children = row(206, 333, 201, 0, "访客丁", "新回复")
			}
			main = row(201, uid, 0, count, "访客甲", "待核对评论")
		case "202":
			if !f.removed["204"] {
				count = 1
				children = child
			}
			main = row(202, 303, 0, count, "访客乙", "带回复的主评论")
		case "203":
			main = row(203, 101, 0, 0, "作者", "号主评论")
		case "205":
			main = row(205, 303, 0, 0, "访客乙", "只被我拉黑")
		}
		if path == "/x/v2/reply/reply" && q.Get("root") == id {
			return response(fmt.Sprintf(`{"code":0,"data":{"root":%s,"page":{"count":%d},"replies":[%s]}}`, main, count, children))
		}
		roots = append(roots, main)
	}
	if path == "/x/v2/reply/reply" {
		return response(`{"code":12006}`)
	}
	return response(fmt.Sprintf(`{"code":0,"data":{"page":{"count":%d},"replies":[%s]}}`, len(roots), strings.Join(roots, ",")))
}
