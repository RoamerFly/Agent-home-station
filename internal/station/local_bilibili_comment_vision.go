package station

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mediadecode"
	"wechat-bot/internal/workspacefs"
)

func (b *biliWorkbench) commentImageFrames(ctx context.Context, raw string) ([]deepseek.Image, error) {
	u, err := biliCreatorCoverURL(raw)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	r, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	const limit = 6 << 20
	if r.StatusCode != http.StatusOK {
		return nil, errors.New("评论图片读取失败")
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		return nil, errors.New("评论图片读取失败或超出大小限制")
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/webp":
		return []deepseek.Image{{Data: data, MIME: mime}}, nil
	case "image/gif":
		dir, err := os.MkdirTemp("", "bili-comment-gif-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "comment.gif")
		if err := os.WriteFile(path, data, 0600); err != nil {
			return nil, err
		}
		sampled, err := mediadecode.SampleGIF(ctx, path, dir, 3)
		if err != nil {
			return nil, err
		}
		frames := make([]deepseek.Image, 0, len(sampled))
		for _, frame := range sampled {
			frames = append(frames, deepseek.Image{Data: frame.Data, MIME: frame.MIME})
		}
		return frames, nil
	default:
		return nil, errors.New("评论图片格式暂不支持识别")
	}
}

func (b *biliWorkbench) commentImageObservation(ctx context.Context, home *localHomeService, a creatorPlatformAccount, work string, urls []string, version string) (string, error) {
	key := localCheckpointKey("bili-comment-visual-v1", version, urls)
	dir := filepath.Join(filepath.Dir(creatorWorkContextPath(home.dataDir, a, work)), work+"-comment-images")
	path := filepath.Join(dir, key+".json")
	if saved, err := readCreatorUnderstanding(path, key); err == nil {
		return saved, nil
	}
	if version == "" {
		return "", errors.New("评论图片识别服务未就绪")
	}
	check := func() error {
		if !b.interestAccountCurrent(home, a) {
			return errors.New("B 站账号或应用状态已变化")
		}
		return ctx.Err()
	}
	if err := check(); err != nil {
		return "", err
	}
	var frames []deepseek.Image
	var counts []int
	attempted := min(len(urls), 3)
	for _, raw := range urls[:attempted] {
		images, err := b.commentImageFrames(ctx, raw)
		if err == nil {
			frames = append(frames, images...)
			counts = append(counts, len(images))
		}
	}
	if len(frames) == 0 {
		return "", errors.New("评论图片或动图暂不可读取")
	}
	prompt := fmt.Sprintf("这些画面是 B 站用户评论里的附件。各附件的画面数量依次是 %v，多帧表示同一动图按时间取样。简要描述可见的人物、动作和文字，用于理解这条评论。", counts)
	observed, err := home.observeLocalStationImages(withCreatorVisualUsage(ctx, a.App, work), "bili-comment:"+localCheckpointKey(a.ID, work, key), prompt, frames, 384, check)
	if err != nil {
		return "", err
	}
	observed = creatorEvidenceText(observed, 500)
	if observed == "" {
		return "", errors.New("评论图片识别未返回内容")
	}
	if len(counts) < len(urls) {
		observed += "（已观察 " + fmt.Sprint(len(counts)) + " 张附件，共 " + fmt.Sprint(len(urls)) + " 张）"
	}
	// The source URL and vision configuration key allow a subsequent draft to
	// reuse the retained observation without downloading the attachment again.
	if len(counts) == attempted {
		if root, err := workspacefs.EnsurePath(dir); err == nil {
			root.Close()
			raw, _ := json.Marshal(creatorUnderstandingRecord{Evidence: key, Text: observed})
			_ = hostfile.WritePrivate(path, raw)
		}
	}
	return observed, nil
}

func attachBiliReplyImages(ctx context.Context, home *localHomeService, a creatorPlatformAccount, work string, targets []creatorReplyTarget) ([]creatorReplyTarget, int) {
	b := home.biliWorkbench
	if b == nil || !validCreatorWorkID(a.App, work) || a.ID == "" {
		return targets, 0
	}
	version := ""
	visionChecked := false
	results := map[string]string{}
	var ready []creatorReplyTarget
	var pending int
	for _, target := range targets {
		target.Chain = append([]creatorCommentExcerpt(nil), target.Chain...)
		for i := range target.Chain {
			line := &target.Chain[i]
			if len(line.ImageURLs) == 0 {
				continue
			}
			if !visionChecked {
				version, _ = home.localStationVisionVersion(ctx)
				visionChecked = true
			}
			key := strings.Join(line.ImageURLs, "\n")
			observation, found := results[key]
			if !found {
				media, cancel := context.WithTimeout(ctx, 25*time.Second)
				observation, _ = b.commentImageObservation(media, home, a, work, line.ImageURLs, version)
				cancel()
				results[key] = observation
			}
			line.ImageObservation = observation
		}
		if len(target.Chain) != 0 {
			last := target.Chain[len(target.Chain)-1]
			if len(last.ImageURLs) != 0 && last.ImageObservation == "" && strings.TrimSpace(last.Text) == "" {
				pending++
				continue
			}
		}
		ready = append(ready, target)
	}
	return ready, pending
}
