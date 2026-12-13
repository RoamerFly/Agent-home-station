package station

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/url"

	"wechat-bot/internal/workbench/biliplatform"
)

type biliOwnContent struct {
	OID, Type string
	Data      map[string]any
}

func biliMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

// Resolve the current platform author, never a caller-supplied owner or the
// author of a repost's embedded original. Comment targets come from this work.
func (b *biliWorkbench) ownedContent(ctx context.Context, in biliWorkbenchInput, cookie, mid string) (biliOwnContent, error) {
	if in.Kind == "dynamic" {
		if !biliInteger.MatchString(in.DynamicID) {
			return biliOwnContent{}, errors.New("请选择我的动态")
		}
		data, err := b.api(ctx, "/x/polymer/web-dynamic/v1/detail", url.Values{"id": {in.DynamicID}}, cookie, false)
		if err != nil {
			return biliOwnContent{}, err
		}
		item := biliMap(data["item"])
		author := biliMap(biliMap(item["modules"])["module_author"])
		if biliString(item["id_str"]) != in.DynamicID || biliString(author["mid"]) != mid {
			return biliOwnContent{}, errors.New("该动态不属于当前登录账号")
		}
		basic := biliMap(item["basic"])
		return biliOwnContent{biliString(basic["comment_id_str"]), biliString(basic["comment_type"]), item}, nil
	}
	bvid := biliBV.FindString(in.BVID)
	if bvid == "" {
		return biliOwnContent{}, errors.New("请选择我的视频")
	}
	video, err := b.video(ctx, bvid, cookie)
	if err != nil {
		return biliOwnContent{}, err
	}
	if biliString(biliMap(video["owner"])["mid"]) != mid {
		return biliOwnContent{}, errors.New("该视频不属于当前登录账号")
	}
	return biliOwnContent{biliString(video["aid"]), "1", video}, nil
}

// The account's public list already identifies each video's cover and comment OID.
type biliPublicWork struct {
	aid, cover         string
	title, description string
	hasDescription     bool
}

type biliWorkItem = biliplatform.WorkItem

func (b *biliWorkbench) myWorks(ctx context.Context, in biliWorkbenchInput, cookie, mid string, nav map[string]any) (any, error) {
	if in.Kind == "dynamic" {
		if len(in.Cursor) > 256 {
			return nil, errors.New("动态续读位置无效")
		}
		q := url.Values{"host_mid": {mid}, "timezone_offset": {"-480"}, "features": {"itemOpusStyle,commentsNewVersion"}}
		if in.Cursor != "" {
			q.Set("offset", in.Cursor)
		}
		data, err := b.api(ctx, "/x/polymer/web-dynamic/v1/feed/space", q, cookie, false)
		if err != nil {
			return nil, err
		}
		items := []biliWorkItem{}
		seen := map[string]bool{}
		rows, ok := data["items"].([]any)
		if !ok && data["items"] != nil {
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
			dynamic := biliMap(modules["module_dynamic"])
			desc := biliString(biliMap(dynamic["desc"])["text"])
			major := biliMap(dynamic["major"])
			title := biliString(biliMap(major["archive"])["title"])
			if desc == "" {
				desc = biliString(biliMap(biliMap(major["opus"])["summary"])["text"])
			}
			if title == "" {
				title = "动态 " + id
			}
			items = append(items, biliWorkItem{Kind: "dynamic", ID: id, DynamicID: id, Title: title, Text: desc, Published: biliString(author["pub_ts"]), URL: "https://t.bilibili.com/" + id})
		}
		cursor := biliString(data["offset"])
		more := data["has_more"] == true || biliString(data["has_more"]) == "1"
		if more && (cursor == "" || cursor == in.Cursor) {
			return nil, errors.New("B站未返回新的动态续读位置")
		}
		return map[string]any{"items": items, "kind": "dynamic", "account_mid": mid, "next_cursor": cursor, "has_more": more, "page_size": len(rows)}, nil
	}
	if in.Page == 0 {
		in.Page = 1
	}
	if in.PageSize == 0 {
		in.PageSize = 20
	}
	if in.Page < 1 || in.PageSize < 1 || in.PageSize > 50 || len(in.Keyword) > 256 {
		return nil, errors.New("视频页码需大于0，每页1至50条，关键词最多256字节")
	}
	videos, err := biliplatform.Videos(ctx, func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
		return b.api(ctx, path, q, cookie, false)
	}, mid, nav, in.Page, in.PageSize, in.Keyword)
	if err != nil {
		return nil, err
	}
	items, total, count := videos.Items, videos.Total, videos.Count
	known := make(map[string]biliPublicWork, len(videos.Known))
	for id, v := range videos.Known {
		known[id] = biliPublicWork{aid: v.AID, cover: v.Cover, title: v.Title, description: v.Description, hasDescription: v.HasDescription}
	}
	session := sha256.Sum256([]byte(cookie))
	b.publicWorksMu.Lock()
	if b.publicWorks == nil || b.publicWorksSession != session || b.publicWorksMID != mid {
		b.publicWorks = make(map[string]biliPublicWork)
		b.publicWorksSession, b.publicWorksMID = session, mid
	}
	for id, work := range known {
		b.publicWorks[id] = work
	}
	b.publicWorksMu.Unlock()
	if in.Page == 1 && in.Keyword == "" && len(items) > 0 && b.onLatestWork != nil {
		b.onLatestWork(cookie, mid, items[0].BVID)
	}
	return map[string]any{"items": items, "kind": "video", "account_mid": mid, "page": in.Page, "page_size": in.PageSize, "total": total, "has_more": int64(in.Page)*int64(in.PageSize) < count}, nil
}

func (b *biliWorkbench) restoreBrowseCatalog(cookie, mid string, works []biliBrowseWork) {
	b.publicWorksMu.Lock()
	defer b.publicWorksMu.Unlock()
	session := sha256.Sum256([]byte(cookie))
	if b.publicWorks == nil || b.publicWorksSession != session || b.publicWorksMID != mid {
		b.publicWorks = make(map[string]biliPublicWork, len(works))
		b.publicWorksSession, b.publicWorksMID = session, mid
	}
	for _, work := range works {
		if _, current := b.publicWorks[work.BVID]; !current {
			b.publicWorks[work.BVID] = biliPublicWork{aid: work.AID, cover: work.Cover, title: work.Title, description: work.Text, hasDescription: work.Text != ""}
		}
	}
}

func (b *biliWorkbench) catalogWork(cookie, mid, id string) biliPublicWork {
	b.publicWorksMu.RLock()
	defer b.publicWorksMu.RUnlock()
	if cookie == "" || b.publicWorksSession != sha256.Sum256([]byte(cookie)) || mid != "" && b.publicWorksMID != mid {
		return biliPublicWork{}
	}
	return b.publicWorks[id]
}

// WBI is Bilibili's request-signature protocol, using keys from the current nav
// response. MD5 here is the platform protocol, not a password/security digest.
func biliSignSpace(q url.Values, nav map[string]any, ts int64) error {
	return biliplatform.SignSpace(q, nav, ts)
}
