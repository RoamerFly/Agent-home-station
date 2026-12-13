package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mediadecode"
	"wechat-bot/internal/workbenchlink"
)

type audioLibrary interface {
	WorkAudio(context.Context, string, string, string, string, string, float64, float64, func(float64, float64, float64, []byte) error) error
}

type audioChoice struct {
	Resume string  `json:"resume"`
	Start  float64 `json:"start"`
	Length float64 `json:"length"`
	Port   int     `json:"port"`
	Model  string  `json:"model"`
}

type workTranscript struct {
	Binding  string  `json:"binding"`
	ID       string  `json:"id"`
	CID      string  `json:"cid"`
	Via      string  `json:"via"`
	Start    float64 `json:"start"`
	End      float64 `json:"end"`
	Duration float64 `json:"duration"`
	Text     string  `json:"text"`
	Notice   string  `json:"notice,omitempty"`
	Speech   bool    `json:"speech"`
}

func (s *reviewer) transcribeWork(ctx context.Context, lib videoLibrary, in videoInput, cfg settings, source workbenchlink.WorkSource, base, station string, confirm func(context.Context) error) (videoResult, error) {
	var out videoResult
	audio, ok := lib.(audioLibrary)
	if !ok || !mediadecode.Available() {
		return out, errors.New("请将 FFmpeg 和 FFprobe 加入 Windows PATH 后重启工作台，画面解读可单独使用")
	}
	q, c := in.reviewRequest, in.Audio
	if c.Length <= 0 || c.Start < 0 || c.Start+c.Length <= c.Start {
		return out, errors.New("请填写有效的起点和转写时长")
	}
	var version string
	call := func(wav []byte) (string, error) {
		if err := confirm(ctx); err != nil {
			return "", err
		}
		if station == "" {
			return localTranscription(ctx, c, wav)
		}
		reply, e := s.station(ctx, cfg, workbenchlink.Request{Operation: "work-audio", Revision: cfg.Revision, ExpectedStation: station, AudioVersion: version, Audio: wav})
		if e != nil {
			return "", e
		}
		if reply.AudioVersion != version || reply.Meter.StationRevision != station {
			return "", errChanged
		}
		if reply.NoSpeech {
			return "", nil
		}
		return reply.Text, nil
	}
	if station != "" {
		if c.Port != 0 || c.Model != "" {
			return out, errChanged
		}
		reply, e := s.station(ctx, cfg, workbenchlink.Request{Operation: "work-audio-context", Revision: cfg.Revision, ExpectedStation: station})
		if e != nil {
			return out, e
		}
		version = reply.AudioVersion
		if version == "" || reply.Meter.StationRevision != station {
			return out, errChanged
		}
		out.Via = "工作站本机语音识别"
	} else {
		if cfg.Source != "independent" || c.Port < 1 || c.Port > 65535 || strings.TrimSpace(c.Model) == "" || strings.ContainsAny(c.Model, "\r\n") {
			return out, errors.New("请填写自己启动的本机语音识别服务端口和模型名")
		}
		out.Via = fmt.Sprintf("本机 127.0.0.1:%d · %s", c.Port, c.Model)
	}
	var prior workTranscript
	cache := "audio-" + base + ".bin"
	if e := s.record(cache, &prior, nil); e != nil {
		return out, e
	}
	binding := videoHash(base, version, c.Port, c.Model)
	if c.Resume != "" && (prior.ID != c.Resume || prior.Binding != binding || c.Start != prior.End) {
		return out, errors.New("原转写或本机服务已变化，请核对原端口与模型后继续，或开始新的转写")
	}
	out.Proof = videoHash("audio-v1", base, c, source.Catalog, version, prior.ID)
	if q.Action == "audio-plan" {
		return out, nil
	}
	if q.Confirm != out.Proof {
		return out, errChanged
	}
	release, err := hostfile.TryLock(filepath.Join(s.dir, "video-"+base+".lock"))
	if err != nil {
		return out, errors.New("作品正在处理，请稍后重试")
	}
	defer release()
	if err = confirm(ctx); err != nil {
		return out, err
	}
	cid, err := lib.VideoCID(ctx, q.Account, q.Login, q.Work, source.AID)
	if err != nil {
		return out, err
	}
	var current workTranscript
	if e := s.record(cache, &current, nil); e != nil || current.ID != prior.ID {
		return out, errChanged
	}
	tr := workTranscript{Binding: binding, Start: c.Start, End: c.Start, Via: out.Via, CID: cid}
	if c.Resume != "" {
		if cid != prior.CID {
			return out, errors.New("分 P 已变化，请重新转写")
		}
		tr.Start, tr.Speech = prior.Start, prior.Speech
	}
	var lines strings.Builder
	save := func(value workTranscript) error {
		value.Text = strings.TrimSpace(lines.String())
		if c.Resume != "" {
			value.Text = prior.Text + "\n" + value.Text
		}
		value.ID = videoHash(out.Proof, value)
		var disk workTranscript
		if e := s.record(cache, &disk, func() error { disk = value; return ctx.Err() }); e != nil {
			return e
		}
		out.Track = &value
		return nil
	}
	err = audio.WorkAudio(ctx, q.Account, q.Login, q.Work, source.AID, cid, c.Start, c.Length, func(start, end, duration float64, wav []byte) error {
		if c.Resume != "" && duration != prior.Duration {
			return errors.New("视频时长已变化，请重新转写")
		}
		text, e := call(wav)
		if e != nil {
			return e
		}
		if e = confirm(ctx); e != nil {
			return e
		}
		text = strings.TrimSpace(text)
		if text == "" {
			text = "（未识别到语音）"
		} else {
			tr.Speech = true
		}
		fmt.Fprintf(&lines, "[%.3f–%.3f 秒] %s\n", start, end, text)
		tr.Duration, tr.End = duration, end
		if end+0.001 < min(duration, c.Start+c.Length) {
			page := tr
			page.Notice = fmt.Sprintf("已保存至 %.3f 秒。任务中断后可从这里继续。", end)
			return save(page)
		}
		return nil
	})
	if e := confirm(ctx); e != nil {
		return out, e
	}
	if err != nil && lines.Len() == 0 {
		return out, err
	}
	if lines.Len() == 0 {
		return out, errors.New("未读取到可用音频")
	}
	if err != nil {
		tr.Notice = fmt.Sprintf("部分完成，%s。可从 %.3f 秒继续。", err.Error(), tr.End)
	} else if tr.End+0.001 < min(tr.Duration, c.Start+c.Length) {
		tr.Notice = "音轨提前结束，已列出实际读取范围。"
	}
	if e := save(tr); e != nil {
		return out, e
	}
	return out, confirm(ctx)
}

// The independent application only accepts a numeric port, never a remote
// URL, proxy, redirect, station credential or application model key.
func localTranscription(ctx context.Context, c audioChoice, wav []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", c.Model)
	part, err := mw.CreateFormFile("file", "audio.wav")
	if err != nil {
		return "", err
	}
	if _, err = part.Write(wav); err != nil {
		return "", err
	}
	if err = mw.Close(); err != nil {
		return "", err
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/v1/audio/transcriptions", c.Port)
	req, err := http.NewRequestWithContext(ctx, "POST", url, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("无法连接本机语音识别服务，请检查端口和服务状态")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	var result struct {
		Text *string `json:"text"`
	}
	if err != nil || res.StatusCode != 200 || len(data) > 1<<20 || !utf8.Valid(data) || json.Unmarshal(data, &result) != nil || result.Text == nil {
		return "", errors.New("本机服务未返回有效的转写文字，请核对模型名和接口")
	}
	return *result.Text, nil
}
