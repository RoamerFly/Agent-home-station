package bilidesktop

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	"wechat-bot/internal/mediadecode"
	"wechat-bot/internal/workbench/biliplatform"
	"wechat-bot/internal/workspacefs"
)

// Read only the authenticated user's single playable MP4. The decoder never
// receives a remote URL, the app cookie or a caller-supplied local path.
func (l *Library) WorkAudio(ctx context.Context, mid, login, id, aid, cid string, start, length float64, visit func(float64, float64, float64, []byte) error) error {
	a, err := l.session()
	if err != nil || mid == "" || mid != a.MID || login != a.Revision {
		return errChanged
	}
	check := func() error {
		now, e := l.session()
		if e != nil || a.Revision != now.Revision || mid != now.MID {
			return errChanged
		}
		return ctx.Err()
	}
	var urls []*url.URL
	if err = l.refresh(ctx, a, func(get biliplatform.Get, _ map[string]any) error {
		actual, e := ownedVideoCID(ctx, get, mid, id, aid)
		if e != nil {
			return e
		}
		if actual != cid {
			return errChanged
		}
		urls, e = biliplatform.VideoSources(ctx, get, id, cid)
		return e
	}); err != nil {
		return err
	}
	dir, err := workspacefs.EnsurePath(l.dir)
	if err != nil {
		return errStorage
	}
	defer dir.Close()
	folder, err := os.MkdirTemp(l.dir, "audio-")
	if err != nil {
		return errStorage
	}
	defer os.Remove(folder)
	input, output := filepath.Join(folder, "source.mp4"), filepath.Join(folder, "part.wav")
	defer os.Remove(input)
	defer os.Remove(output)
	if err = l.downloadAudioSource(ctx, urls, folder, input, check); err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	duration, e := mediadecode.ProbeDuration(ctx, input)
	if e != nil {
		return errors.New("无法确定视频时长，请检查视频或 FFprobe")
	}
	if start >= duration {
		return errors.New("转写起点已超过视频时长")
	}
	end := min(start+length, duration)
	// Thirty seconds of 16 kHz PCM16 fits the encrypted station request.
	for at := start; at < end; {
		if err = check(); err != nil {
			return err
		}
		want := min(30, end-at)
		wav, decoded, e := mediadecode.ExtractAudioRange(ctx, input, output, at, want)
		switch {
		case errors.Is(e, mediadecode.ErrNoAudioTrack):
			return errors.New("这个视频没有音轨，可直接生成画面解读")
		case errors.Is(e, mediadecode.ErrAudioRangeEmpty):
			return errors.New("所选时段没有可读取的音频")
		case e != nil:
			return errors.New("音轨解码失败，请检查 FFmpeg 和视频格式")
		}
		if err = check(); err != nil {
			return err
		}
		if e = visit(at, at+decoded, duration, wav); e != nil {
			return e
		}
		if decoded+0.001 < want {
			break
		}
		at += want
	}
	return check()
}

func (l *Library) downloadAudioSource(ctx context.Context, urls []*url.URL, folder, input string, check func() error) error {
	client := &http.Client{Transport: l.client.Transport, CheckRedirect: l.client.CheckRedirect}
	if client.Transport == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ResponseHeaderTimeout = 25 * time.Second
		client.Transport = tr
		defer tr.CloseIdleConnections()
	}
	res, err := biliplatform.OpenVideo(ctx, client, urls, "", check)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	path, err := windows.UTF16PtrFromString(folder)
	var free uint64
	if err != nil || windows.GetDiskFreeSpaceEx(path, &free, nil, nil) != nil {
		return errStorage
	}
	const scratch = 8 << 20 // reserve room for a decoded page
	if free <= scratch || res.ContentLength > int64(free-scratch) {
		return errors.New("本机空间不足，无法暂存视频并转写")
	}
	f, err := os.OpenFile(input, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errStorage
	}
	n, readErr := io.Copy(f, io.LimitReader(res.Body, int64(free-scratch)+1))
	if e := f.Close(); e != nil || readErr != nil || n <= 0 || n > int64(free-scratch) || res.ContentLength >= 0 && n != res.ContentLength {
		return errors.New("视频下载不完整，未转写")
	}
	return nil
}
