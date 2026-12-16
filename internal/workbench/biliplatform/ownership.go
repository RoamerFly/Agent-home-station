package biliplatform

import (
	"context"
	"errors"
	"net/url"
)

type OwnedContent struct {
	OID, Type string
	Data      map[string]any
}

// OwnedVideo always resolves the outer video using the current session.
// If a cached or reviewed AID is available, bind it to this lookup too.
func OwnedVideo(ctx context.Context, get Get, mid, bvid, expectedAID string) (OwnedContent, error) {
	if !biliInteger.MatchString(mid) || bvid == "" || biliBV.FindString(bvid) != bvid {
		return OwnedContent{}, errors.New("请选择当前登录账号的视频")
	}
	view, err := get(ctx, "/x/web-interface/view", url.Values{"bvid": {bvid}})
	if err != nil {
		return OwnedContent{}, err
	}
	if biliString(biliMap(view["owner"])["mid"]) != mid {
		return OwnedContent{}, errors.New("该视频不属于当前登录账号")
	}
	aid := biliString(view["aid"])
	if biliString(view["bvid"]) != bvid || !biliInteger.MatchString(aid) || expectedAID != "" && aid != expectedAID {
		return OwnedContent{}, errors.New("视频编号与所选作品不符，请刷新作品")
	}
	return OwnedContent{OID: aid, Type: "1", Data: view}, nil
}

// For a repost, the author and comment target belong to the wrapper.
func OwnedDynamic(ctx context.Context, get Get, mid, id string) (OwnedContent, error) {
	if !biliInteger.MatchString(id) || !biliInteger.MatchString(mid) {
		return OwnedContent{}, errors.New("请选择我的动态")
	}
	data, err := get(ctx, "/x/polymer/web-dynamic/v1/detail", url.Values{"id": {id}})
	if err != nil {
		return OwnedContent{}, err
	}
	item := biliMap(data["item"])
	author := biliMap(biliMap(item["modules"])["module_author"])
	if biliString(item["id_str"]) != id || biliString(author["mid"]) != mid {
		return OwnedContent{}, errors.New("该动态不属于当前登录账号")
	}
	basic := biliMap(item["basic"])
	return OwnedContent{OID: biliString(basic["comment_id_str"]), Type: biliString(basic["comment_type"]), Data: item}, nil
}

// DynamicItem keeps the wrapper identity even when the post shares another work.
func DynamicItem(item map[string]any) WorkItem {
	id := biliString(item["id_str"])
	modules := biliMap(item["modules"])
	author := biliMap(modules["module_author"])
	dynamic := biliMap(modules["module_dynamic"])
	desc := biliString(biliMap(dynamic["desc"])["text"])
	major := biliMap(dynamic["major"])
	title := biliString(biliMap(major["archive"])["title"])
	if title == "" {
		title = biliString(biliMap(major["opus"])["title"])
	}
	if desc == "" {
		desc = biliString(biliMap(biliMap(major["opus"])["summary"])["text"])
	}
	if title == "" {
		title = "动态 " + id
	}
	return WorkItem{Kind: "dynamic", ID: id, DynamicID: id, Title: title, Text: desc, Published: biliString(author["pub_ts"]), URL: "https://t.bilibili.com/" + id}
}

// DynamicPictures only considers the selected post's own ordered pictures.
// A repost's original and embedded video covers are separate works.
func DynamicPictures(item map[string]any) ([]string, error) {
	modules := biliMap(item["modules"])
	major := biliMap(biliMap(modules["module_dynamic"])["major"])
	raw, field := biliMap(major["opus"])["pics"], "url"
	if raw == nil {
		raw, field = biliMap(major["draw"])["items"], "src"
	}
	if raw == nil {
		return nil, nil
	}
	rows, ok := raw.([]any)
	if !ok {
		return nil, ErrIncomplete
	}
	var sources []string
	for _, row := range rows {
		u, err := CoverURL(biliString(biliMap(row)[field]))
		if err != nil {
			return nil, errors.New("无法核对动态配图地址")
		}
		sources = append(sources, u.String())
	}
	return sources, nil
}

func Dynamics(ctx context.Context, get Get, mid, offset string) (map[string]any, error) {
	if !biliInteger.MatchString(mid) {
		return nil, errors.New("请先登录 B 站")
	}
	if len(offset) > 256 {
		return nil, errors.New("动态续读位置无效")
	}
	q := url.Values{"host_mid": {mid}, "timezone_offset": {"-480"}, "features": {"itemOpusStyle,commentsNewVersion"}}
	if offset != "" {
		q.Set("offset", offset)
	}
	data, err := get(ctx, "/x/polymer/web-dynamic/v1/feed/space", q)
	if err != nil {
		return nil, err
	}
	items := []WorkItem{}
	seen := map[string]bool{}
	rows, ok := data["items"].([]any)
	if _, present := data["items"]; !present || !ok && data["items"] != nil {
		return nil, errors.New("B站动态列表格式无效")
	}
	for _, row := range rows {
		item := biliMap(row)
		id := biliString(item["id_str"])
		modules := biliMap(item["modules"])
		author := biliMap(modules["module_author"])
		if !biliInteger.MatchString(id) || seen[id] || biliString(author["mid"]) != mid {
			continue
		}
		seen[id] = true
		items = append(items, DynamicItem(item))
	}
	cursor := biliString(data["offset"])
	more := data["has_more"] == true || biliString(data["has_more"]) == "1"
	if more && (cursor == "" || cursor == offset) {
		return nil, errors.New("B站未返回新的动态续读位置")
	}
	return map[string]any{"items": items, "kind": "dynamic", "account_mid": mid, "next_cursor": cursor, "has_more": more, "page_size": len(rows)}, nil
}
