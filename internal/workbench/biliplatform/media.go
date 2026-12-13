package biliplatform

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

func VideoSources(ctx context.Context, get Get, id, cid string) ([]*url.URL, error) {
	if !biliInteger.MatchString(cid) {
		return nil, errors.New("B 站未返回视频分 P")
	}
	query := url.Values{"bvid": {id}, "cid": {cid}, "qn": {"32"}, "fnval": {"0"}, "fourk": {"0"}}
	data, err := get(ctx, "/x/player/playurl", query)
	if err != nil {
		return nil, err
	}
	files, _ := data["durl"].([]any)
	if len(files) != 1 || data["is_preview"] == true || biliString(data["is_preview"]) == "1" {
		return nil, errors.New("B 站未提供可内嵌播放的完整视频")
	}
	file := biliMap(files[0])
	backups, _ := file["backup_url"].([]any)
	var sources []*url.URL
	seen := map[string]bool{}
	for _, candidate := range append([]any{file["url"]}, backups...) {
		raw := biliString(candidate)
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" ||
			!strings.HasSuffix(strings.ToLower(u.Hostname()), ".bilivideo.com") || seen[raw] {
			continue
		}
		seen[raw] = true
		sources = append(sources, u)
	}
	if len(sources) == 0 {
		return nil, errors.New("B 站未返回可用的视频播放线路")
	}
	return sources, nil
}

func CoverURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return nil, errors.New("B 站未返回可用封面地址")
	}
	host := strings.ToLower(u.Hostname())
	if (!strings.HasSuffix(host, ".hdslb.com") && !strings.HasSuffix(host, ".biliimg.com")) || !strings.HasPrefix(u.Path, "/bfs/") {
		return nil, errors.New("B 站未返回可用封面地址")
	}
	u.Scheme = "https"
	return u, nil
}

func OpenVideo(ctx context.Context, client *http.Client, sources []*url.URL, byteRange string, check func() error) (*http.Response, error) {
	for _, u := range sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := check(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			continue
		}
		req.Header.Set("Referer", "https://www.bilibili.com/")
		req.Header.Set("User-Agent", "Mozilla/5.0")
		req.Header.Set("Accept-Encoding", "identity")
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		response, err := client.Do(req)
		if err != nil {
			continue
		}
		media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if media == "video/mp4" || media == "application/octet-stream" {
			if byteRange == "" && response.StatusCode == http.StatusOK ||
				byteRange != "" && response.StatusCode == http.StatusPartialContent && response.Header.Get("Content-Range") != "" {
				return response, nil
			}
		}
		if byteRange != "" && response.StatusCode == http.StatusRequestedRangeNotSatisfiable && response.Header.Get("Content-Range") != "" {
			response.Body.Close()
			response.Body = http.NoBody
			response.Header.Del("Content-Length")
			return response, nil
		}
		response.Body.Close()
	}
	return nil, errors.New("B 站暂未提供可读取的视频线路")
}

func StreamVideo(w http.ResponseWriter, response *http.Response) {
	for _, key := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
		if value := response.Header.Get(key); value != "" {
			w.Header().Set(key, value)
		}
	}
	if response.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		w.Header().Set("Content-Type", "video/mp4")
	}
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, response.Body)
}

func ReadImage(ctx context.Context, client *http.Client, u *url.URL, kind string) (string, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", nil, errors.New("媒体地址不可用")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Accept-Encoding", "identity")
	response, err := client.Do(req)
	if err != nil {
		return "", nil, errors.New("B 站媒体连接失败")
	}
	defer response.Body.Close()
	media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	validType := media == "image/jpeg" || media == "image/png" || media == "image/webp" || media == "image/avif" || kind == "comment-image" && media == "image/gif"
	if !validType || response.StatusCode != http.StatusOK {
		return "", nil, errors.New("B 站媒体返回不可用")
	}
	const maxCover = 10 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, maxCover+1))
	if err != nil || len(data) > maxCover {
		return "", nil, errors.New("B 站图片不可读取")
	}
	return media, data, nil
}
