package assistant

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbenchlink"
)

type videoLibrary interface {
	WorkSource(context.Context, string, string, string) (workbenchlink.WorkSource, error)
	VideoCID(context.Context, string, string, string, string) (string, error)
}

type videoInput struct {
	Audio    audioChoice `json:"audio"`
	UseAudio string      `json:"use_audio"`
	Refresh  bool        `json:"refresh"`
	reviewRequest
	CID      string                      `json:"cid"`
	Overview workbenchlink.VideoOverview `json:"overview"`
	Frames   []deepseek.Image            `json:"frames"`
}

type videoObservation struct {
	AudioID    string                      `json:"audio_id,omitempty"`
	AudioRange string                      `json:"audio_range,omitempty"`
	Captured   time.Time                   `json:"captured"`
	CID        string                      `json:"cid,omitempty"`
	Summary    string                      `json:"summary,omitempty"`
	Overview   workbenchlink.VideoOverview `json:"overview"`
}

type videoResult struct {
	Track *workTranscript `json:"track,omitempty"`
	Via   string          `json:"via,omitempty"`
	videoObservation
	Understanding string `json:"understanding,omitempty"`
	Proof         string `json:"proof"`
	Model         string `json:"model"`
	Inherit       bool   `json:"inherit"`
}

func (s *reviewer) registerUnderstanding(mux *http.ServeMux, lib videoLibrary) {
	mux.HandleFunc("POST /api/understanding", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		var in videoInput
		if !readRequest(r, &in) || in.Login == "" || !in.target("1").valid() || !s.allowed(in.target("1")) {
			respond(w, nil, errChanged)
			return
		}
		// Bound the model request, not the total number of local ASR pages.
		var ctx context.Context
		var cancel context.CancelFunc
		if in.Action == "audio" {
			ctx, cancel = context.WithCancel(r.Context())
		} else {
			ctx, cancel = context.WithTimeout(r.Context(), 5*time.Minute)
		}
		defer cancel()
		stop := context.AfterFunc(s.lifetime, cancel)
		defer stop()
		out, e := s.videoAction(ctx, lib, in)
		respond(w, out, e)
	})
}

func observationKey(account, login, work, aid, title, desc, revision, station string) string {
	return videoHash("video-v1", account, login, work, aid, title, desc, revision, station)
}

func videoHash(parts ...any) string {
	data, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (s *reviewer) videoAction(ctx context.Context, lib videoLibrary, in videoInput) (videoResult, error) {
	var out videoResult
	q := in.reviewRequest
	cfg, err := s.read()
	if err != nil {
		return out, err
	}
	if cfg.Revision == "" {
		return out, errors.New("请先在「角色及设置」保存支持图像的模型")
	}
	source, err := lib.WorkSource(ctx, q.Account, q.Login, q.Work)
	if err != nil {
		return out, err
	}
	out.Model = "独立 AI · " + cfg.Model
	var station, persona string
	audioAction := q.Action == "audio-plan" || q.Action == "audio"
	audioAllowed := true
	info := func(ctx context.Context) (workbenchlink.Reply, error) {
		return s.station(ctx, cfg, workbenchlink.Request{Operation: "review-context", Revision: cfg.Revision, Inherit: cfg.Inherit})
	}
	if cfg.Source == "station" {
		status, e := info(ctx)
		if e != nil {
			return out, e
		}
		if !status.WorkVideoAvailable || status.Meter.StationRevision == "" {
			return out, errors.New("请在新版工作站单独允许本人视频解读，再重新保存工作站连接")
		}
		audioAllowed = status.AudioAvailable
		station, persona = status.Meter.StationRevision, status.Meter.PersonaVersion
		out.Model = "工作站 AI · " + status.Model
		out.Inherit = cfg.Inherit
	} else if cfg.Source != "independent" || cfg.Provider != "compatible" || cfg.Inherit || !cfg.public().Ready {
		return out, errors.New("请先配置支持图像输入的 OpenAI 兼容模型")
	}
	// The observation contains only sampled image evidence. An edited note
	// invalidates interpretation but can reuse the original visual observation.
	// A routine catalogue sync updates the timestamp even for an unchanged
	// video. Keep that timestamp in the in-flight guard only.
	base := observationKey(q.Account, q.Login, q.Work, source.AID, source.Title, source.Description, cfg.Revision, station)
	summary := "frames-" + base + ".bin"
	resultName := func(obs videoObservation) string {
		return interpretationName(base, obs, source.NoteRevision, source.Note, persona)
	}
	check := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, e := s.read()
		if e != nil || current != cfg {
			return errChanged
		}
		actual, e := lib.WorkSource(ctx, q.Account, q.Login, q.Work)
		if e != nil || actual != source {
			return errChanged
		}
		return nil
	}
	confirm := func(ctx context.Context) error {
		if e := check(ctx); e != nil {
			return e
		}
		if station != "" {
			status, e := info(ctx)
			if e != nil {
				return e
			}
			if !status.WorkVideoAvailable || status.Meter.StationRevision != station || status.Meter.PersonaVersion != persona {
				return errChanged
			}
		}
		return nil
	}
	if (audioAction || in.UseAudio != "") && !audioAllowed {
		return out, errors.New("请在配套工作站单独开启本人视频音轨转写并重新连接")
	}
	if audioAction {
		watched, stop := watchWork(ctx, check)
		defer stop(nil)
		return s.transcribeWork(watched, lib, in, cfg, source, base, station, confirm)
	}
	if audioAllowed {
		var track workTranscript
		if e := s.record("audio-"+base+".bin", &track, nil); e != nil {
			return out, e
		}
		if track.ID != "" {
			out.Track = &track
		}
	}
	if err = s.record(summary, &out.videoObservation, nil); err != nil {
		return out, err
	}
	previous := resultName(out.videoObservation)
	if in.Refresh {
		out.videoObservation = videoObservation{}
	}
	if in.UseAudio != "" {
		if out.Track == nil || !out.Track.Speech || out.Track.ID != in.UseAudio {
			return out, errors.New("请先核对当前作品的音轨转写")
		}
		if out.CID != "" && out.CID != out.Track.CID {
			return out, errors.New("视频分 P 已更换，请更新画面解读后再试")
		}
		out.AudioID = in.UseAudio
		out.AudioRange = fmt.Sprintf("转写 %.3f–%.3f 秒", out.Track.Start, out.Track.End)
	}
	name := resultName(out.videoObservation)
	out.Proof = videoHash(name, in.Refresh)
	if !in.Refresh && previous == name {
		err = s.record(name, &out.Understanding, nil)
	}
	if err != nil {
		return out, err
	}
	if err = check(ctx); err != nil {
		return out, err
	}
	if q.Action == "preview" {
		return out, nil
	}
	if q.Confirm != out.Proof || q.Action != "prepare" && q.Action != "analyze" {
		return out, errChanged
	}
	if out.Understanding != "" && previous == name {
		return out, nil
	}
	if in.UseAudio != "" && out.Summary != "" {
		cid, e := lib.VideoCID(ctx, q.Account, q.Login, q.Work, source.AID)
		if e != nil {
			return out, e
		}
		if cid != out.Track.CID {
			return out, errors.New("视频分 P 已变化，请重新转写")
		}
	}
	if out.Summary == "" {
		cid, e := lib.VideoCID(ctx, q.Account, q.Login, q.Work, source.AID)
		if e != nil {
			return out, e
		}
		if in.UseAudio != "" && cid != out.Track.CID {
			return out, errors.New("分 P 已变化，请重新转写")
		}
		if q.Action == "prepare" {
			out.CID = cid
			return out, check(ctx)
		}
		if in.CID != cid {
			return out, errors.New("视频分 P 已变化，请刷新作品重新取样")
		}
		out.CID = cid
		out.Overview = in.Overview
	} else if q.Action == "prepare" {
		return out, nil
	}
	release, e := hostfile.TryLock(filepath.Join(s.dir, "video-"+base+".lock"))
	if e != nil {
		return out, errors.New("此作品已有解读任务，请稍后再查看")
	}
	defer release()
	var latest videoObservation
	if e = s.record(summary, &latest, nil); e != nil {
		return out, e
	}
	if resultName(latest) != previous {
		return out, errChanged
	}
	if in.UseAudio != "" {
		var track workTranscript
		if e = s.record("audio-"+base+".bin", &track, nil); e != nil || track.ID != in.UseAudio {
			return out, errChanged
		}
	} else if !in.Refresh {
		if e = s.record(name, &out.Understanding, nil); e != nil || out.Understanding != "" {
			return out, e
		}
		// An edited note may reuse the frames, but never re-send an old transcript.
		out.AudioID, out.AudioRange = "", ""
		name = resultName(out.videoObservation)
	}
	if err = confirm(ctx); err != nil {
		return out, err
	}
	ctx, cancel := watchWork(ctx, check)
	defer cancel(nil)
	invoke := s.workRunner(ctx, q, cfg, station, strings.TrimPrefix(out.Model, "工作站 AI · "), check, confirm)
	if out.Summary == "" {
		prompt, e := in.Overview.Prompt(in.Frames)
		if e != nil {
			return out, e
		}
		text, e := invoke("work-vision", workbenchlink.Request{Operation: "work-vision", Overview: in.Overview, Frames: in.Frames}, func(ctx context.Context, c *deepseek.Client) (string, error) {
			return c.VisionWithBudget(ctx, prompt, in.Frames, 1024)
		})
		if e != nil {
			return out, e
		}
		out.Summary = text
		out.Captured = time.Now().UTC()
		name = resultName(out.videoObservation)
		if !in.Refresh && in.UseAudio == "" {
			var disk videoObservation
			if e = s.record(summary, &disk, func() error { disk = out.videoObservation; return ctx.Err() }); e != nil {
				return out, e
			}
		}
	}
	material := workbenchlink.WorkMaterial{Title: source.Title, Description: source.Description, Note: source.Note, Observation: out.Summary}
	if in.UseAudio != "" {
		material.Transcript = out.Track.Text
	}
	messages := material.Messages()
	if len(messages) == 0 {
		return out, errors.New("作品资料过长，请缩短备注或转写时间范围后再试")
	}
	text, e := invoke("work-understanding", workbenchlink.Request{Operation: "work-understanding", Material: material, Role: cfg.Role, Inherit: cfg.Inherit, ExpectedPersona: persona}, func(ctx context.Context, c *deepseek.Client) (string, error) {
		return c.Chat(ctx, workbenchlink.WorkInstruction+cfg.Role, messages)
	})
	if e != nil {
		return out, e
	}
	var disk string
	if e = s.record(name, &disk, func() error { disk = text; return ctx.Err() }); e != nil {
		return out, e
	}
	if in.Refresh || in.UseAudio != "" || latest.AudioID != "" {
		// Publish the new observation only after both stages have succeeded.
		if e = confirm(ctx); e != nil {
			return out, e
		}
		var saved videoObservation
		if e = s.record(summary, &saved, func() error { saved = out.videoObservation; return ctx.Err() }); e != nil {
			return out, e
		}
	}
	out.Understanding = text
	out.Proof = videoHash(name, false)
	return out, confirm(ctx)
}

func watchWork(ctx context.Context, check func(context.Context) error) (context.Context, context.CancelCauseFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := check(ctx); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()

	return ctx, cancel
}

type workCall func(context.Context, *deepseek.Client) (string, error)
type workInvoke func(string, workbenchlink.Request, workCall) (string, error)

func (s *reviewer) workRunner(ctx context.Context, q reviewRequest, cfg settings, station, stationModel string, check, confirm func(context.Context) error) workInvoke {
	return func(kind string, req workbenchlink.Request, run workCall) (string, error) {
		task := generation{Kind: kind, ID: rand.Text(), Application: s.app, Source: cfg.Source, Model: cfg.Model, Revision: cfg.Revision, Target: Target{Account: q.Account, Scope: "account", Work: q.Work}, Started: time.Now().UTC(), State: "started"}
		if station != "" {
			task.Model = stationModel
		}
		if _, e := s.generations(&task); e != nil {
			return "", e
		}
		var text string
		e := check(ctx)
		if e == nil && station != "" {
			req.Revision, req.ExpectedStation = cfg.Revision, station
			reply, problem := s.station(ctx, cfg, req)
			task.Meter = reply.Meter
			task.Inherit = req.Inherit && reply.Meter.PersonaVersion != ""
			text, e = reply.Text, problem
			if e == nil && (reply.Meter.StationRevision != station || reply.Meter.PersonaVersion != req.ExpectedPersona) {
				e = errChanged
			}
		} else if e == nil {
			client, problem := cfg.client()
			if problem != nil {
				e = problem
			} else {
				defer client.CloseIdleConnections()
				text, e = run(deepseek.WithUsageObserver(deepseek.WithRequestGuard(ctx, check), task.Meter.Observe), client)
				if e != nil {
					e = errors.New("独立模型处理作品失败，请检查视觉能力和模型配置，未切换模型")
				}
			}
		}
		if cause := context.Cause(ctx); cause != nil {
			e = cause
		}
		if e == nil {
			e = confirm(ctx)
		}
		if e == nil && strings.TrimSpace(text) == "" {
			e = errors.New("作品分析未返回有效内容")
		}
		if saved := s.finishGeneration(ctx, &task, e); e == nil {
			e = saved
		}
		return strings.TrimSpace(text), e
	}
}
