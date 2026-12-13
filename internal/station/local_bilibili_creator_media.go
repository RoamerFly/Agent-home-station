package station

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/biliplatform"
)

func (b *biliWorkbench) creatorMediaSources(ctx context.Context, id, kind string) ([]*url.URL, error) {
	b.mu.Lock()
	cookie := b.cookie()
	b.mu.Unlock()
	if kind == "cover" {
		if u, err := biliCreatorCoverURL(b.catalogWork(cookie, "", id).cover); err == nil {
			return []*url.URL{u}, nil
		}
	}
	nav, err := b.creatorAccount(ctx, cookie)
	if err != nil {
		return nil, err
	}
	work, err := b.ownedContent(ctx, biliWorkbenchInput{Kind: "video", BVID: id}, cookie, biliString(nav["mid"]))
	if err != nil {
		return nil, err
	}
	if kind == "cover" {
		u, err := biliCreatorCoverURL(biliString(work.Data["pic"]))
		if err != nil {
			return nil, err
		}
		return []*url.URL{u}, nil
	}
	return b.verifiedVideoSources(ctx, id, cookie, work)
}

func (b *biliWorkbench) creatorAccount(ctx context.Context, cookie string) (map[string]any, error) {
	if err := b.powerCheck(); err != nil {
		return nil, err
	}
	if cookie == "" {
		return nil, errors.New("请先连接 B 站账号")
	}
	nav, err := b.api(ctx, "/x/web-interface/nav", nil, cookie, false)
	if err != nil || nav["isLogin"] != true || !biliInteger.MatchString(biliString(nav["mid"])) {
		return nil, errors.New("B 站登录已失效")
	}
	return nav, nil
}

func (b *biliWorkbench) verifiedVideoSources(ctx context.Context, id, cookie string, work biliOwnContent) ([]*url.URL, error) {
	return biliplatform.VideoSources(ctx, func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
		return b.api(ctx, path, q, cookie, false)
	}, id, biliString(work.Data["cid"]))
}

func biliCreatorCoverURL(raw string) (*url.URL, error) { return biliplatform.CoverURL(raw) }

const biliCreatorAvatarRoute = "/api/local/apps/bilibili/workbench/avatar"

func biliCreatorAvatarURL(raw string) (*url.URL, error) {
	u, err := biliCreatorCoverURL(raw)
	if err != nil || len(raw) > 1024 || !strings.HasPrefix(u.Path, "/bfs/face/") {
		return nil, errors.New("B 站头像地址不可用")
	}
	u.Fragment, u.RawQuery, u.ForceQuery = "", "", false
	return u, nil
}

func biliCreatorAvatarPath(raw string) string {
	u, err := biliCreatorAvatarURL(raw)
	if err != nil {
		return ""
	}
	return biliCreatorAvatarRoute + "?image=" + url.QueryEscape(u.String())
}

const biliCreatorCommentImageRoute = "/api/local/apps/bilibili/workbench/comment-image"

func biliCommentImageURLs(content map[string]any) []string {
	var images []string
	seen := map[string]bool{}
	add := func(raw string) {
		u, err := biliCreatorCoverURL(raw)
		if err != nil || len(raw) > 1024 {
			return
		}
		u.Fragment, u.RawQuery, u.ForceQuery = "", "", false
		key := u.String()
		if !seen[key] {
			seen[key] = true
			images = append(images, key)
		}
	}
	pictures, _ := content["pictures"].([]any)
	for _, picture := range pictures {
		entry := biliMap(picture)
		raw := biliString(entry["gif_url"])
		if raw == "" {
			raw = biliString(entry["img_src"])
		}
		add(raw)
	}
	emotes := biliMap(content["emote"])
	message := biliString(content["message"])
	for _, token := range slices.Sorted(maps.Keys(emotes)) {
		if token == "" || !strings.Contains(message, token) {
			continue
		}
		emote := biliMap(emotes[token])
		raw := biliString(emote["gif_url"])
		if raw == "" {
			raw = biliString(emote["url"])
			u, err := url.Parse(raw)
			if err != nil || !strings.HasSuffix(strings.ToLower(u.Path), ".gif") {
				continue
			}
		}
		add(raw)
	}
	return images
}

func biliLocalCommentImageURLs(source []string) []string {
	out := make([]string, 0, len(source))
	for _, raw := range source {
		out = append(out, biliCreatorCommentImageRoute+"?image="+url.QueryEscape(raw))
	}
	return out
}

func biliAddCommentMedia(row map[string]any) {
	if member := biliMap(row["member"]); member != nil {
		member["avatar_url"] = biliCreatorAvatarPath(biliString(member["avatar"]))
	}
	content := biliMap(row["content"])
	if images := biliCommentImageURLs(content); len(images) > 0 {
		content["image_urls"] = biliLocalCommentImageURLs(images)
	}
}

func (b *biliWorkbench) serveCreatorCommentImage(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("image")
	u, err := biliCreatorCoverURL(raw)
	if err != nil || len(raw) > 1024 {
		websession.Fail(w, http.StatusBadRequest, "B 站评论图片地址不可用")
		return
	}
	u.Fragment, u.RawQuery, u.ForceQuery = "", "", false
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	b.serveCreatorMediaURL(w, r, u, "comment-image")
}

func (b *biliWorkbench) serveCreatorAvatar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	u, err := biliCreatorAvatarURL(r.URL.Query().Get("image"))
	if err != nil {
		websession.Fail(w, http.StatusBadRequest, err.Error())
		return
	}
	b.serveCreatorMediaURL(w, r, u, "avatar")
}

func (b *biliWorkbench) serveCreatorMedia(w http.ResponseWriter, r *http.Request) {
	id, kind := r.PathValue("id"), r.PathValue("kind")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if biliBV.FindString(id) != id || id == "" || kind != "cover" && kind != "video" {
		websession.Fail(w, http.StatusBadRequest, "作品媒体编号无效")
		return
	}
	sources, err := b.creatorMediaSources(r.Context(), id, kind)
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	if kind == "cover" {
		b.serveCreatorMediaURL(w, r, sources[0], kind)
		return
	}
	response, err := b.openCreatorVideo(r.Context(), sources, r.Header.Get("Range"))
	if err != nil {
		websession.Fail(w, http.StatusBadGateway, err.Error())
		return
	}
	defer response.Body.Close()
	biliplatform.StreamVideo(w, response)
}

func (b *biliWorkbench) openCreatorVideo(ctx context.Context, sources []*url.URL, byteRange string) (*http.Response, error) {
	return biliplatform.OpenVideo(ctx, b.client, sources, byteRange, b.powerCheck)
}

func (b *biliWorkbench) serveCreatorMediaURL(w http.ResponseWriter, r *http.Request, u *url.URL, kind string) {
	if err := b.powerCheck(); err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	media, data, err := biliplatform.ReadImage(r.Context(), b.client, u, kind)
	if err != nil {
		websession.Fail(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", media)
	_, _ = w.Write(data)
}
