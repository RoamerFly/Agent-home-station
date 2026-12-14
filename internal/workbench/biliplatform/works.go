package biliplatform

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Get func(context.Context, string, url.Values) (map[string]any, error)

var biliBV = regexp.MustCompile("BV[0-9A-Za-z]{10}")

func biliMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

type Metadata struct {
	AID, Cover, Title, Description string
	HasDescription                 bool
}
type VideoPage struct {
	Items []WorkItem
	Known map[string]Metadata
	Total string
	Count int64
}
type WorkItem struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	BVID      string `json:"bvid,omitempty"`
	DynamicID string `json:"dynamic_id,omitempty"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Published string `json:"published"`
	URL       string `json:"url"`
}

func Videos(ctx context.Context, get Get, mid string, nav map[string]any, page, size int, keyword string) (VideoPage, error) {
	q := url.Values{"mid": {mid}, "pn": {fmt.Sprint(page)}, "ps": {fmt.Sprint(size)}, "order": {"pubdate"}, "tid": {"0"}, "keyword": {keyword}, "platform": {"web"}, "web_location": {"1550101"}}
	if err := SignSpace(q, nav, time.Now().Unix()); err != nil {
		return VideoPage{}, err
	}
	data, err := get(ctx, "/x/space/wbi/arc/search", q)
	if err != nil {
		return VideoPage{}, err
	}
	rows, ok := biliMap(data["list"])["vlist"].([]any)
	if !ok {
		return VideoPage{}, errors.New("B站视频列表格式无效")
	}
	items := []WorkItem{}
	known := make(map[string]Metadata, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		item := biliMap(row)
		bvid := biliString(item["bvid"])
		if bvid == "" || biliBV.FindString(bvid) != bvid || seen[bvid] || biliString(item["mid"]) != mid {
			continue
		}
		seen[bvid] = true
		description, hasDescription := item["description"].(string)
		known[bvid] = Metadata{AID: biliString(item["aid"]), Cover: biliString(item["pic"]),
			Title: biliString(item["title"]), Description: description, HasDescription: hasDescription}
		items = append(items, WorkItem{Kind: "video", ID: bvid, BVID: bvid, Title: biliString(item["title"]), Text: biliString(item["description"]), Published: biliString(item["created"]), URL: "https://www.bilibili.com/video/" + bvid + "/"})
	}
	total := biliString(biliMap(data["page"])["count"])
	count, err := strconv.ParseInt(total, 10, 64)
	if err != nil || count < 0 {
		return VideoPage{}, errors.New("B站视频总数无效")
	}
	return VideoPage{items, known, total, count}, nil
}
func SignSpace(q url.Values, nav map[string]any, ts int64) error {
	wbi := biliMap(nav["wbi_img"])
	key := func(v any) string {
		u, err := url.Parse(biliString(v))
		if err != nil {
			return ""
		}
		name := path.Base(u.Path)
		return strings.TrimSuffix(name, path.Ext(name))
	}
	raw := key(wbi["img_url"]) + key(wbi["sub_url"])
	if len(raw) != 64 {
		return errors.New("B站未返回视频列表签名信息，请重新连接账号")
	}
	table := []int{46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35, 27, 43, 5, 49, 33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13}
	mix := make([]byte, 32)
	for i, n := range table {
		mix[i] = raw[n]
	}
	q.Del("w_rid")
	q.Set("wts", fmt.Sprint(ts))
	for k, values := range q {
		for i, v := range values {
			values[i] = strings.Map(func(r rune) rune {
				if strings.ContainsRune("!'()*", r) {
					return -1
				}
				return r
			}, v)
		}
		q[k] = values
	}
	digest := md5.Sum([]byte(q.Encode() + string(mix)))
	q.Set("w_rid", hex.EncodeToString(digest[:]))
	return nil
}
