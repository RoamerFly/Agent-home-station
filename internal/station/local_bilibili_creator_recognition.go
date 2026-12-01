package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"wechat-bot/internal/mediaobserve"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workspacefs"
)

func (b *biliWorkbench) scheduleLatestRecognition(home *localHomeService, cookie, mid, id string) {
	if home.artifacts == nil || home.artifacts.chat == nil {
		return
	}
	chat := home.artifacts.chat
	key := localCheckpointKey(cookie, mid, id)
	b.recognitionMu.Lock()
	if b.recognitionActive || b.recognitionKey == key && time.Now().Before(b.recognitionNext) {
		b.recognitionMu.Unlock()
		return
	}
	b.recognitionActive = true
	b.recognitionMu.Unlock()

	go func() {
		defer func() {
			b.recognitionMu.Lock()
			b.recognitionActive = false
			b.recognitionKey, b.recognitionNext = key, time.Now().Add(5*time.Minute)
			b.recognitionMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(chat.ctx, 4*time.Minute)
		defer cancel()
		owner, err := home.applicationOwner()
		if err != nil {
			return
		}
		a := creatorPlatformAccount{App: "bilibili", Fish: owner.FishID, Owner: owner.ID, ID: mid, Cookie: cookie}
		check := func() error {
			if !b.interestAccountCurrent(home, a) {
				return errors.New("B 站账号或授权已变化")
			}
			return ctx.Err()
		}
		if check() != nil {
			return
		}
		work, err := b.creatorReplyContext(ctx, home, a, id)
		if err == nil {
			_, _ = chat.loadCreatorUnderstanding(ctx, a, work, true, check)
		}
	}()
}

var errCreatorRecognitionBusy = errors.New("此视频正在识别")

type biliCreatorRecognition struct {
	Video   string              `json:"video"`
	CID     string              `json:"cid"`
	SHA256  string              `json:"media_sha256"`
	Summary string              `json:"summary"`
	Frames  []float64           `json:"frame_times"`
	Work    *creatorWorkContext `json:"work,omitempty"`
}

func (b *biliWorkbench) recognitionPath(mid, id, cid string) string {
	return filepath.Join(b.dir, "recognition", localCheckpointKey(mid, id, cid)+".json")
}

func (b *biliWorkbench) cachedRecognition(mid, id, cid string) (biliCreatorRecognition, error) {
	var record biliCreatorRecognition
	file := b.recognitionPath(mid, id, cid)
	root, err := workspacefs.OpenPath(filepath.Dir(file))
	if err != nil {
		return record, err
	}
	defer root.Close()
	data, err := workspacefs.OpenRegular(root, filepath.Base(file))
	if err != nil {
		return record, err
	}
	defer data.Close()
	if err := json.NewDecoder(io.LimitReader(data, 256<<10)).Decode(&record); err != nil {
		return biliCreatorRecognition{}, err
	}
	if record.Video != id || record.CID != cid || !localDouyinPublicationHex(record.SHA256) || record.Summary == "" || len(record.Frames) == 0 {
		return biliCreatorRecognition{}, errors.New("作品识别记录无法核对")
	}
	return record, nil
}

func (b *biliWorkbench) recognitionRoutes(owner *websession.Store, mux *http.ServeMux, home *localHomeService) {
	handle := owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		if id == "" || biliBV.FindString(id) != id {
			websession.Fail(w, http.StatusBadRequest, "请选择一个 B 站作品")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
		defer cancel()
		b.mu.Lock()
		cookie := b.cookie()
		b.mu.Unlock()
		nav, err := b.creatorAccount(ctx, cookie)
		if err != nil {
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
		mid := biliString(nav["mid"])
		identity, err := home.applicationOwner()
		if err != nil {
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
		a := creatorPlatformAccount{App: "bilibili", Fish: identity.FishID, Owner: identity.ID, ID: mid, Cookie: cookie}
		respond := func(record biliCreatorRecognition, work creatorWorkContext) {
			b.mergeCreatorMetadata(a, &work)
			chat := home.artifacts.chat
			evidence, err := chat.loadCreatorUnderstanding(ctx, a, work, r.Method == http.MethodPost, func() error {
				if !b.interestAccountCurrent(home, a) {
					return errors.New("B 站账号已变化")
				}
				return ctx.Err()
			})
			if errors.Is(err, errCreatorUnderstandingBusy) {
				websession.Respond(w, http.StatusAccepted, map[string]string{"state": "understanding"})
				return
			}
			if err != nil {
				websession.Fail(w, http.StatusConflict, err.Error())
				return
			}
			record.Work = &evidence
			websession.Respond(w, http.StatusOK, record)
		}
		if saved, err := readCreatorWorkContext(home.dataDir, a, id, ""); err == nil {
			respond(biliCreatorRecognition{Video: id, Summary: saved.Recognition}, saved)
			return
		}
		work, err := b.ownedContent(ctx, biliWorkbenchInput{Kind: "video", BVID: id}, cookie, mid)
		if err != nil {
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
		cid := biliString(work.Data["cid"])
		if !biliInteger.MatchString(cid) {
			websession.Fail(w, http.StatusConflict, "作品分 P 暂不可用")
			return
		}
		record, err := b.cachedRecognition(mid, id, cid)
		if err == nil {
			evidence, err := saveBiliCreatorReplyContext(home.dataDir, a, id, work, record.Summary)
			if err != nil {
				websession.Fail(w, http.StatusConflict, err.Error())
				return
			}
			respond(record, evidence)
			return
		}
		if !errors.Is(err, os.ErrNotExist) {
			websession.Fail(w, http.StatusConflict, "作品识别缓存不可读")
			return
		}
		if r.Method == http.MethodGet {
			websession.Respond(w, http.StatusOK, map[string]string{"state": "not_recognized"})
			return
		}
		record, err = b.recognizeCreatorVideo(ctx, home, cookie, mid, id, work)
		if errors.Is(err, errCreatorRecognitionBusy) {
			websession.Respond(w, http.StatusAccepted, map[string]string{"state": "recognizing"})
			return
		}
		if err != nil {
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
		evidence, err := saveBiliCreatorReplyContext(home.dataDir, a, id, work, record.Summary)
		if err != nil {
			websession.Fail(w, http.StatusConflict, err.Error())
			return
		}
		respond(record, evidence)
	})
	mux.HandleFunc("GET /api/local/apps/bilibili/workbench/recognition/{id}", handle)
	mux.HandleFunc("POST /api/local/apps/bilibili/workbench/recognition/{id}", handle)
}

func (b *biliWorkbench) recognizeCreatorVideo(ctx context.Context, home *localHomeService, cookie, mid, id string, work biliOwnContent) (biliCreatorRecognition, error) {
	var value biliCreatorRecognition
	if err := b.powerCheck(); err != nil {
		return value, err
	}
	cid := biliString(work.Data["cid"])
	file := b.recognitionPath(mid, id, cid)
	root, err := workspacefs.EnsurePath(filepath.Dir(file))
	if err != nil {
		return value, err
	}
	_ = root.Close()
	unlock, err := hostfile.TryLock(file + ".lock")
	if err != nil {
		if hostfile.IsLockBusy(err) {
			return value, errCreatorRecognitionBusy
		}
		return value, fmt.Errorf("无法打开作品识别锁：%w", err)
	}
	defer unlock()
	if cached, err := b.cachedRecognition(mid, id, cid); err == nil {
		return cached, nil
	}
	check := func() error {
		if err := b.powerCheck(); err != nil {
			return err
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.cookie() != cookie {
			return errors.New("B 站账号已变化")
		}
		return ctx.Err()
	}
	version, err := home.localStationVisionVersion(ctx)
	if err != nil {
		return value, errors.New("请启用工作站的媒体理解视觉服务")
	}
	video, err := b.verifiedMediaURL(ctx, id, "video", cookie, work)
	if err != nil {
		return value, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(file), "video-")
	if err != nil {
		return value, err
	}
	defer os.RemoveAll(stage)
	request, err := http.NewRequestWithContext(ctx, "GET", video.String(), nil)
	if err != nil {
		return value, err
	}
	request.Header.Set("Referer", "https://www.bilibili.com/")
	response, err := b.client.Do(request)
	if err != nil {
		return value, errors.New("B 站原视频下载失败")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return value, fmt.Errorf("B 站原视频下载返回 HTTP %d", response.StatusCode)
	}
	const maxVideo = 512 << 20
	path := filepath.Join(stage, "source.mp4")
	media, err := os.Create(path)
	if err != nil {
		return value, err
	}
	digest := sha256.New()
	size, readErr := io.Copy(io.MultiWriter(media, digest), io.LimitReader(response.Body, maxVideo+1))
	if err := errors.Join(readErr, media.Close()); err != nil || size == 0 {
		return value, errors.New("B 站视频下载未完成")
	}
	if size > maxVideo {
		return value, errors.New("当前视频超过 512 MiB 的单次识别容量")
	}
	page, err := mediaobserve.SampleOverviewFrames(ctx, path, stage, 12)
	if err != nil {
		return value, errors.New("视频画面提取失败，请检查 FFmpeg")
	}
	frames := make([]deepseek.Image, 0, len(page.Frames))
	times := make([]float64, 0, len(page.Frames))
	for _, frame := range page.Frames {
		frames = append(frames, frame.Image)
		times = append(times, frame.TimeSeconds)
	}
	hash := hex.EncodeToString(digest.Sum(nil))
	prompt := fmt.Sprintf("这些是同一视频从头到尾采样的画面，采样时间为 %v 秒，视频长 %.1f 秒。简述可见的场景、人物和事件，供作者回复评论时参考。标记可见的时间段。", times, page.DurationSeconds)
	text, err := home.observeLocalStationImages(ctx, "bili-creator:"+localCheckpointKey(mid, id, cid, hash, version), prompt, frames, 0, check)
	if err != nil || strings.TrimSpace(text) == "" {
		return value, errors.New("视觉服务未返回作品识别结果")
	}
	if err := check(); err != nil {
		return value, err
	}
	value = biliCreatorRecognition{Video: id, CID: cid, SHA256: hash, Summary: strings.TrimSpace(text), Frames: times}
	raw, _ := json.Marshal(value)
	return value, hostfile.WritePrivate(file, raw)
}
