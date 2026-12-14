package station

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/url"

	"wechat-bot/internal/workbench/biliplatform"
)

type biliOwnContent = biliplatform.OwnedContent

func biliMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

func (b *biliWorkbench) ownedContent(ctx context.Context, in biliWorkbenchInput, cookie, mid string) (biliOwnContent, error) {
	get := b.platformReader(cookie)
	if in.Kind == "dynamic" {
		return biliplatform.OwnedDynamic(ctx, get, mid, in.DynamicID)
	}
	bvid := biliBV.FindString(in.BVID)
	return biliplatform.OwnedVideo(ctx, get, mid, bvid, b.catalogWork(cookie, mid, bvid).aid)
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
		return biliplatform.Dynamics(ctx, b.platformReader(cookie), mid, in.Cursor)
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
	videos, err := biliplatform.Videos(ctx, b.platformReader(cookie), mid, nav, in.Page, in.PageSize, in.Keyword)
	if err != nil {
		return nil, err
	}
	items, total, count := videos.Items, videos.Total, videos.Count
	b.rememberVideos(cookie, mid, videos.Known, false)
	if in.Page == 1 && in.Keyword == "" && len(items) > 0 && b.onLatestWork != nil {
		b.onLatestWork(cookie, mid, items[0].BVID)
	}
	return map[string]any{"items": items, "kind": "video", "account_mid": mid, "page": in.Page, "page_size": in.PageSize, "total": total, "has_more": int64(in.Page)*int64(in.PageSize) < count}, nil
}

func (b *biliWorkbench) rememberVideos(cookie, mid string, metadata map[string]biliplatform.Metadata, replace bool) {
	session := sha256.Sum256([]byte(cookie))
	b.publicWorksMu.Lock()
	defer b.publicWorksMu.Unlock()
	if replace || b.publicWorks == nil || b.publicWorksSession != session || b.publicWorksMID != mid {
		b.publicWorks = make(map[string]biliPublicWork, len(metadata))
		b.publicWorksSession, b.publicWorksMID = session, mid
	}
	for id, v := range metadata {
		b.publicWorks[id] = biliPublicWork{aid: v.AID, cover: v.Cover, title: v.Title, description: v.Description, hasDescription: v.HasDescription}
	}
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
