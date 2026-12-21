package bilidesktop

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Used by Go tests and by the test-only desktop overlay. No network fallback.
var autoFixture, dmFixture bool

func dmRow(id uint64, at time.Time, text string) string {
	row := binary.AppendUvarint([]byte{8}, id)
	row = binary.AppendUvarint(append(row, 64), uint64(at.Unix()))
	field := func(k byte, v string) { row = append(binary.AppendUvarint(append(row, k*8+2), uint64(len(v))), v...) }
	field(6, "abcd")
	field(7, text)
	field(12, strconv.FormatUint(id, 10))
	return string(append(binary.AppendUvarint([]byte{10}, uint64(len(row))), row...))
}

type fixtureTransport struct {
	Record func(string)
	Fail   func() bool
}

var reviewFixture, deliveryFixture, pictureFixture, rootReceiptFixture bool
var dynamicLike atomic.Int32
var rootLike atomic.Int32
var missedReceipt atomic.Bool
var fixtureMP4 = []byte("test-only-video")

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "cover.hdslb.com" || r.URL.Host == "test.bilivideo.com" {
		if r.Method != "GET" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "https://www.bilibili.com/" {
			return nil, fmt.Errorf("invalid media request")
		}
		rr := httptest.NewRecorder()
		if r.URL.Host == "test.bilivideo.com" {
			f.Record(r.URL.Path + " " + r.Header.Get("Range"))
			rr.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(rr, r, "test.mp4", time.Time{}, bytes.NewReader(fixtureMP4))
		} else {
			f.Record(r.URL.Path)
			if r.URL.Path == "/bfs/animation.gif" {
				if r.URL.RawQuery != "" {
					return nil, fmt.Errorf("unexpected query")
				}
				rr.Header().Set("Content-Type", "image/gif")
				g := gif.GIF{}
				for i := 0; i < 3; i++ {
					img := image.NewPaletted(image.Rect(0, 0, 30, 20), color.Palette{color.Black, color.White})
					img.SetColorIndex(4+i*8, 10, 1)
					g.Image = append(g.Image, img)
					g.Delay = append(g.Delay, 10)
				}
				if e := gif.EncodeAll(rr, &g); e != nil {
					return nil, e
				}
				return rr.Result(), nil
			}
			rr.Header().Set("Content-Type", "image/png")
			img := image.NewRGBA(image.Rect(0, 0, 80, 45))
			for x := 0; x < 80; x++ {
				for y := 0; y < 45; y++ {
					img.Set(x, y, color.RGBA{uint8(x * 3), uint8(y * 5), 80, 255})
				}
			}
			_ = png.Encode(rr, img)
		}
		return rr.Result(), nil
	}
	if deliveryFixture && r.Method == "POST" && r.URL.Host == "api.bilibili.com" && r.ParseForm() == nil && r.PostForm.Get("type") == "17" {
		if r.PostForm.Get("csrf") != "fixture-csrf" || r.PostForm.Get("oid") != "9007199254740997" || !strings.Contains(r.Header.Get("Cookie"), "fixture-first") {
			return nil, fmt.Errorf("wrong dynamic wrapper")
		}
		result := `{"code":0,"data":{}}`
		switch r.URL.Path {
		case "/x/v2/reply/action":
			if r.PostForm.Get("rpid") != "101" {
				return nil, fmt.Errorf("wrong dynamic reaction")
			}
			action := r.PostForm.Get("action")
			if action == "1" {
				dynamicLike.Store(1)
			} else if action == "0" {
				dynamicLike.Store(0)
			} else {
				return nil, fmt.Errorf("bad dynamic action")
			}
			f.Record("DYNAMIC LIKE " + action)
		case "/x/v2/reply/add":
			if r.PostForm.Get("root") != "101" {
				return nil, fmt.Errorf("wrong dynamic root")
			}
			parent := r.PostForm.Get("parent")
			f.Record("DYNAMIC POST " + parent + " " + r.PostForm.Get("message"))
			if parent == "101" {
				return nil, io.ErrUnexpectedEOF
			}
			result = `{"code":0,"data":{"rpid":888,"reply":{"parent":102,"root":101,"oid":9007199254740997,"type":17,"mid":101}}}`
		default:
			return nil, fmt.Errorf("unexpected dynamic write")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(result))}, nil
	}
	if deliveryFixture && r.Method == "POST" && r.URL.String() == "https://api.bilibili.com/x/v2/reply/action" {
		if r.ParseForm() != nil || r.PostForm.Get("csrf") != "fixture-csrf" || r.PostForm.Get("oid") != "777" || r.PostForm.Get("type") != "1" || !strings.Contains(r.Header.Get("Cookie"), "fixture-first") {
			return nil, fmt.Errorf("invalid synthetic credentials")
		}
		id, action := r.PostForm.Get("rpid"), r.PostForm.Get("action")
		f.Record("REACT " + id + " " + action)
		if id == "101" {
			if action == "1" {
				rootLike.Store(1)
			} else {
				rootLike.Store(0)
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":null}`))}, nil
	}
	if dmFixture && r.Method == "POST" && r.URL.String() == "https://api.bilibili.com/x/v2/dm/thumbup/add" {
		if r.ParseForm() != nil || r.Form.Get("csrf") != "fixture-csrf" || r.Form.Get("oid") != "888" || r.Form.Get("op") != "1" || r.Form.Get("platform") != "web_player" || !strings.Contains(r.Header.Get("Cookie"), "fixture-first") {
			return nil, fmt.Errorf("wrong dm request")
		}
		id := r.Form.Get("dmid")
		f.Record("DMLIKE " + id)
		if id == "903" {
			return nil, io.ErrUnexpectedEOF
		}
		if id == "904" {
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"125"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"code":0}`))}, nil
	}
	if deliveryFixture && r.Method == "POST" && r.URL.String() == "https://api.bilibili.com/x/v2/reply/add" {
		if r.ParseForm() != nil || r.PostForm.Get("csrf") != "fixture-csrf" || r.PostForm.Get("oid") != "777" || !strings.Contains(r.Header.Get("Cookie"), "fixture-first") {
			return nil, fmt.Errorf("invalid synthetic credentials")
		}
		parent := r.PostForm.Get("parent")
		f.Record("POST " + r.PostForm.Get("root") + " " + parent + " " + r.PostForm.Get("message"))
		if parent == "106" {
			missedReceipt.Store(true)
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"rpid":987654321012345678,"reply":{"root":101,"parent":101,"oid":777,"mid":101}}}`))}, nil
	}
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
	case "/x/polymer/web-dynamic/v1/feed/space":
		if q.Get("host_mid") != mid {
			return nil, fmt.Errorf("wrong dynamic owner")
		}
		if f.Fail() {
			return nil, io.ErrUnexpectedEOF
		}
		switch q.Get("offset") {
		case "":
			raw = fmt.Sprintf(`{"code":0,"data":{"has_more":true,"offset":"more","items":[{"id_str":"9007199254740993","modules":{"module_author":{"mid":%s,"pub_ts":1770451200},"module_dynamic":{"desc":{"text":"动态摘要%s"}}}},{"id_str":"1","modules":{"module_author":{"mid":999},"module_dynamic":{"desc":{"text":"别人的动态"}}}}]}}`, mid, mid)
		case "more":
			raw = fmt.Sprintf(`{"code":0,"data":{"has_more":false,"items":[{"id_str":"9007199254740995","modules":{"module_author":{"mid":%s,"pub_ts":1770451000},"module_dynamic":{"major":{"opus":{"summary":{"text":"下一页动态"}}}}}}]}}`, mid)
		default:
			return nil, fmt.Errorf("wrong dynamic cursor")
		}
	case "/x/polymer/web-dynamic/v1/detail":
		if q.Get("id") != "9007199254740993" {
			return nil, fmt.Errorf("wrong dynamic")
		}
		if f.Fail() {
			mid = "999"
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"item":{"id_str":"9007199254740993","modules":{"module_author":{"mid":%s},"module_dynamic":{"desc":{"text":"动态完整内容%s"},"major":{"opus":{"pics":[{"url":"https://cover.hdslb.com/bfs/first.png"},{"url":"https://cover.hdslb.com/bfs/animation.gif"}]}}}},"basic":{"comment_id_str":"9007199254740997","comment_type":17},"orig":{"basic":{"comment_id_str":"777","comment_type":1}}}}}`, mid, mid)
	case "/x/space/wbi/arc/search":
		if q.Get("mid") != mid || q.Get("w_rid") == "" {
			return nil, fmt.Errorf("invalid space query")
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"page":{"count":1},"list":{"vlist":[{"mid":%s,"aid":777,"bvid":"BV1DEMO00001","title":"本机作品%s","description":"作品介绍","pic":"https://cover.hdslb.com/bfs/test.png","created":1770451200}]}}}`, mid, mid)
		if f.Fail() {
			raw = `{"code":0,"data":{"page":{"count":2},"list":{"vlist":[]}}}`
		}
	case "/x/web-interface/view":
		if q.Get("bvid") != "BV1DEMO00001" {
			return nil, fmt.Errorf("unexpected work")
		}
		if f.Fail() {
			mid = "999"
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"aid":777,"bvid":"BV1DEMO00001","cid":888,"owner":{"mid":%s}}}`, mid)
		if dmFixture {
			raw = strings.Replace(raw, `"cid":888`, `"cid":888,"duration":370`, 1)
		}
	case "/x/v2/dm/web/seg.so":
		if !dmFixture || q.Get("pid") != "777" || q.Get("oid") != "888" || q.Get("type") != "1" {
			return nil, fmt.Errorf("incorrect player query")
		}
		if q.Get("segment_index") == "2" {
			raw = dmRow(901, time.Date(2024, 1, 10, 3, 0, 0, 0, time.UTC), "已点过")
			if autoFixture {
				raw += dmRow(905, time.Now().Add(-2*time.Second), "新弹幕")
			}
		}
	case "/x/v2/dm/history/index":
		if !dmFixture || q.Get("oid") != "888" {
			return nil, fmt.Errorf("incorrect history query")
		}
		raw = fmt.Sprintf(`{"code":0,"data":["%s-10"]}`, q.Get("month"))
	case "/x/v2/dm/web/history/seg.so":
		day, e := time.Parse(time.DateOnly, q.Get("date"))
		if !dmFixture || e != nil || q.Get("oid") != "888" {
			return nil, fmt.Errorf("incorrect history day")
		}
		switch day.Month() {
		case 1:
			raw = dmRow(901, day, "已点过") + dmRow(98123456789012345, day, "合成历史弹幕") + dmRow(902, day, "过滤项")
		case 2:
			raw = dmRow(903, day, "无回执")
		case 3:
			raw = dmRow(904, day, "限频")
		case 4:
			return nil, io.ErrUnexpectedEOF
		case 5:
			raw = dmRow(906, day.AddDate(0, -1, 0), "时间不符")
		}
	case "/x/v2/dm/thumbup/stats":
		if !dmFixture || q.Get("oid") != "888" {
			return nil, fmt.Errorf("incorrect status")
		}
		state := 0
		if q.Get("ids") == "901" {
			state = 1
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"%[1]s":{"id_str":"%[1]s","user_like":%[2]d}}}`, q.Get("ids"), state)
	case "/x/player/playurl":
		if q.Get("cid") != "888" || q.Get("bvid") != "BV1DEMO00001" {
			return nil, fmt.Errorf("unexpected video")
		}
		raw = `{"code":0,"data":{"durl":[{"url":"https://test.bilivideo.com/test.mp4"}]}}`
	case "/x/v2/reply":
		if q.Get("oid") == "9007199254740997" && q.Get("type") == "17" {
			raw = `{"code":0,"data":{"page":{"count":1},"replies":[{"oid":9007199254740997,"type":17,"rpid":101,"mid":303,"root":0,"rcount":2,"member":{"uname":"访客"},"content":{"message":"动态主评论"}}]}}`
			raw = strings.Replace(raw, `"mid":303`, fmt.Sprintf(`"mid":303,"action":%d`, dynamicLike.Load()), 1)
			if mid == "202" {
				raw = strings.Replace(raw, `"count":1},"replies":[`, `"count":2},"replies":[{"oid":9007199254740997,"type":17,"rpid":201,"mid":202,"root":0,"rcount":1,"member":{"uname":"号主"},"content":{"message":"号主主评"}},`, 1)
			}
			break
		}
		if q.Get("oid") != "777" {
			return nil, fmt.Errorf("unexpected work")
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"page":{"count":1},"replies":[{"oid":777,"type":1,"rpid":101,"mid":303,"root":0,"rcount":1,"like":2,"member":{"uname":"山间"},"content":{"message":"主评论%s"}}]}}`, mid)
		if reviewFixture {
			raw = `{"code":0,"data":{"page":{"count":4},"replies":[
        {"oid":777,"type":1,"mid":302,"rpid":101,"root":0,"action":0,"like":2,"rcount":0,"member":{"uname":"访客甲"},"content":{"message":"第一条"}},
        {"oid":777,"type":1,"mid":303,"rpid":103,"root":0,"action":0,"rcount":0,"member":{"uname":"访客乙"},"content":{"message":"第二条"}},
        {"oid":777,"type":1,"mid":101,"rpid":104,"root":0,"action":0,"rcount":1,"member":{"uname":"作者"},"content":{"message":"作者根评论"}},
        {"oid":777,"type":1,"mid":305,"rpid":105,"root":0,"action":1,"rcount":1,"member":{"uname":"访客丙"},"content":{"message":"已回复"}}]}}`
		}
		if rootReceiptFixture {
			raw = strings.Replace(raw, `"mid":101,"rpid":104,"root":0,"action":0,"rcount":1,"member":{"uname":"作者"},"content":{"message":"作者根评论"}`, `"mid":304,"rpid":106,"root":0,"action":0,"rcount":0,"member":{"uname":"访客丁"},"content":{"message":"第三条"}`, 1)
		}
		if pictureFixture {
			raw = strings.ReplaceAll(raw, `"message":"第一条"`, `"message":"","pictures":[{"img_src":"https://cover.hdslb.com/bfs/photo.png?private=1"}]`)
			raw = strings.ReplaceAll(raw, `"message":"第二条"`, `"message":"第二条","pictures":[{"img_src":"https://example.invalid/bfs/untrusted.png"}]`)
		}
		if autoFixture {
			raw = strings.ReplaceAll(raw, `"rcount":0`, fmt.Sprintf(`"ctime":%d,"rcount":0`, time.Now().Unix()-2))
		}
	case "/x/v2/reply/reply":
		if mid == "202" && q.Get("oid") == "9007199254740997" && q.Get("type") == "17" && q.Get("root") == "201" {
			raw = `{"code":0,"data":{"root":{"oid":9007199254740997,"type":17,"rpid":201,"mid":202,"root":0,"rcount":1,"content":{"message":"号主主评"}},"page":{"count":1},"replies":[{"oid":9007199254740997,"type":17,"rpid":202,"mid":406,"root":201,"parent":201,"member":{"uname":"访客丁"},"content":{"message":"回复号主"}}]}}`
			break
		}
		if q.Get("oid") == "9007199254740997" && q.Get("type") == "17" && q.Get("root") == "101" {
			raw = `{"code":0,"data":{"root":{"oid":9007199254740997,"type":17,"rpid":101,"mid":303,"root":0,"rcount":2,"content":{"message":"动态主评论"}},"page":{"count":2},"replies":[{"oid":9007199254740997,"type":17,"rpid":102,"mid":404,"root":101,"parent":101,"member":{"uname":"访客乙"},"content":{"message":"动态楼中楼"}},{"oid":9007199254740997,"type":17,"rpid":103,"mid":405,"root":101,"parent":101,"member":{"uname":"访客丙"},"content":{"message":"请看配图","pictures":[{"img_src":"https://cover.hdslb.com/bfs/comment.png"}]}}]}}`
			raw = strings.Replace(raw, `"mid":303`, fmt.Sprintf(`"mid":303,"action":%d`, dynamicLike.Load()), 1)
			break
		}
		if reviewFixture {
			root := q.Get("root")
			if deliveryFixture {
				switch root {
				case "101":
					raw = fmt.Sprintf(`{"code":0,"data":{"root":{"rpid":101,"action":%d,"mid":302,"oid":777,"type":1,"root":0,"content":{"message":"第一条"}},"page":{"count":0},"replies":[]}}`, rootLike.Load())
					return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(raw))}, nil
				case "106":
					raw = `{"code":0,"data":{"root":{"rpid":106,"oid":777,"type":1,"mid":304,"root":0,"content":{"message":"第三条"}},"page":{"count":0},"replies":[]}}`
					if missedReceipt.Load() {
						raw = strings.Replace(raw, `"count":0},"replies":[]`, `"count":1},"replies":[{"oid":777,"type":1,"rpid":987654321012345679,"mid":101,"root":106,"parent":106,"content":{"message":"模拟草稿"}}]`, 1)
					}
					return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(raw))}, nil
				case "103":
					return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(`{"code":12006}`))}, nil
				}
			}
			mid, id := "304", "106"
			if root == "105" {
				mid, id = "101", "107"
			}
			owner := "101"
			if root == "105" {
				owner = "305"
			}
			raw = fmt.Sprintf(`{"code":0,"data":{"root":{"rpid":%s,"oid":777,"type":1,"root":0,"mid":%s,"content":{"message":"作者根评论"}},"page":{"count":1},"replies":[{"oid":777,"type":1,"rpid":%s,"mid":%s,"action":0,"root":%s,"parent":%s,"member":{"uname":"访客丁"},"content":{"message":"子回复"}}]}}`, root, owner, id, mid, root, root)
			if root == "104" && deliveryFixture && missedReceipt.Load() {
				raw = strings.Replace(raw, `"count":1`, `"count":2`, 1)
				raw = strings.Replace(raw, `"replies":[`, `"replies":[{"oid":777,"type":1,"rpid":987654321012345679,"mid":101,"root":104,"parent":106,"content":{"message":"模拟草稿"}},`, 1)
			}
			if pictureFixture && root == "104" {
				raw = strings.ReplaceAll(raw, `"message":"子回复"`, `"message":"子回复[动图]","emote":{"[动图]":{"gif_url":"//cover.hdslb.com/bfs/animation.gif"}}`)
			}
			break
		}
		if q.Get("root") != "101" {
			return nil, fmt.Errorf("unexpected root")
		}
		raw = fmt.Sprintf(`{"code":0,"data":{"root":{"rpid":101,"oid":777,"type":1,"root":0,"mid":303},"page":{"count":1},"replies":[{"oid":777,"type":1,"rpid":102,"mid":404,"root":101,"parent":101,"member":{"uname":"作者"},"content":{"message":"楼中楼%s"}}]}}`, mid)
		if f.Fail() {
			raw = `{"code":12006}`
		}
	default:
		return nil, fmt.Errorf("unexpected endpoint")
	}
	return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(raw))}, nil
}
