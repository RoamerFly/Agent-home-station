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
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbenchlink"
)

type pictureLibrary interface {
	PictureFrames(context.Context, string, string, string, bilibili.ReviewTarget, int) ([]deepseek.Image, error)
}
type pictureRequest struct {
	Revision string `json:"revision"`
	reviewRequest
	Comment string `json:"comment"`
	Checked int64  `json:"checked"`
}
type pictureResult struct {
	Count int    `json:"count"`
	Model string `json:"model"`
	Proof string `json:"proof"`
	Text  string `json:"text"`
}

var errPictureStale = errors.New("图片、账号或设置已变化，请刷新评论后重新识别")
var errPictureMissing = errors.New("评论附件不完整，请刷新评论后核对")
var errPicturePending = errors.New("请先在这条评论下点「识别图片」，再生成回复")

func pictureName(q reviewRequest, t bilibili.ReviewTarget, revision, station string) string {
	data, _ := json.Marshal([]string{q.Account, q.Login, q.Work, t.ID, t.Identity, t.Keys, revision, station})
	return fmt.Sprintf("observation-%x", sha256.Sum256(data))
}
func (s *reviewer) includePicture(q reviewRequest, t *bilibili.ReviewTarget, revision, station string) bool {
	if t.Missing {
		return false
	}
	if t.Pictures == 0 {
		return true
	}
	if len(strings.Fields(t.Keys)) != t.Pictures {
		return false
	}
	var text string
	if s.record(pictureName(q, *t, revision, station)+".bin", &text, nil) != nil || text == "" {
		return false
	}
	t.Observation = text
	return true
}

func (s *reviewer) registerPictures(mux *http.ServeMux, lib pictureLibrary) {
	mux.HandleFunc("POST /api/picture", func(w http.ResponseWriter, r *http.Request) {
		var in pictureRequest
		if !readRequest(r, &in) || in.Login == "" || !in.target(in.Comment).validDraft() || !s.allowed(in.target(in.Comment)) {
			respond(w, nil, errPictureStale)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		stop := context.AfterFunc(s.lifetime, cancel)
		defer stop()
		out, err := s.pictureAction(ctx, lib, in)
		respond(w, out, err)
	})
}

func (s *reviewer) pictureAction(ctx context.Context, lib pictureLibrary, in pictureRequest) (any, error) {
	q := in.reviewRequest
	set, err := s.lib.Review(ctx, q.Account, q.Login, q.Work)
	if err != nil {
		return nil, err
	}
	t, ok := set.Targets[in.Comment]
	if !ok || set.Checked != in.Checked {
		return nil, errPictureStale
	}
	if t.Missing || t.Pictures == 0 || len(strings.Fields(t.Keys)) != t.Pictures {
		return nil, errPictureMissing
	}
	cfg, err := s.read()
	if err != nil {
		return nil, err
	}
	if cfg.Revision == "" {
		return nil, errors.New("请先在「角色及设置」保存支持图像的模型")
	}
	out := pictureResult{Count: t.Pictures, Model: "独立 AI · " + cfg.Model}
	var station, persona string
	if cfg.Source == "station" {
		info, e := s.station(ctx, cfg, workbenchlink.Request{Operation: "review-context", Revision: cfg.Revision, Inherit: cfg.Inherit})
		if e != nil {
			return nil, e
		}
		if !info.VisionAvailable || info.Meter.StationRevision == "" {
			return nil, errors.New("请在新版工作站确认兼容模型支持图片，允许 B 站识图后重新连接")
		}
		station, persona = info.Meter.StationRevision, info.Meter.PersonaVersion
		out.Model = "工作站 AI · " + info.Model
	} else if cfg.Provider != "compatible" || !cfg.public().Ready {
		return nil, errors.New("请先配置支持图像输入的 OpenAI 兼容模型")
	}
	name := pictureName(q, t, cfg.Revision, station)
	out.Proof = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(name, "/", set.Checked, "/", persona))))
	check := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, e := s.read()
		if e != nil || cfg != current || !s.lib.ReviewCurrent(ctx, q.Account, q.Login, q.Work, set) {
			return errPictureStale
		}
		return nil
	}
	if err = check(ctx); err != nil {
		return nil, err
	}
	if err = s.record(name+".bin", &out.Text, nil); err != nil {
		return nil, err
	}
	switch q.Action {
	case "preview":
		return out, nil
	case "draft":
		if in.Revision != cfg.Revision {
			return nil, errPictureStale
		}
		if out.Text == "" {
			return nil, errPicturePending
		}
		comment := prompt{Author: t.Author, Message: t.Text, Root: t.RootText, OwnerNote: set.Note, Observation: out.Text}
		if q.target(t.ID).dynamicDraft() {
			comment.DynamicText = set.Description
		}
		answer, e := s.generate(ctx, generateRequest{Target: q.target(t.ID), Revision: cfg.Revision, expectedStation: station, expectedPersona: persona, Comment: comment, guard: check})
		if e != nil {
			return nil, e
		}
		return answer, check(ctx)
	case "identify":
		if in.Confirm != out.Proof {
			return nil, errPictureStale
		}
	default:
		return nil, errConflict
	}
	unlock, e := hostfile.TryLock(filepath.Join(s.dir, name+".lock"))
	if e != nil {
		return nil, errors.New("此评论已有识图任务，请稍后查看")
	}
	defer unlock()
	if e = s.record(name+".bin", &out.Text, nil); e != nil || out.Text != "" {
		return out, e
	}
	task := generation{ID: rand.Text(), Application: s.app, Source: cfg.Source, Model: cfg.Model, Revision: cfg.Revision, Target: q.target(t.ID), Started: time.Now().UTC(), Kind: "vision", State: "started"}
	if station != "" {
		task.Model = strings.TrimPrefix(out.Model, "工作站 AI · ")
		task.Meter.StationRevision = station
	}
	if _, err = s.generations(&task); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if e := check(ctx); e != nil {
					cancel(e)
					return
				}
			}
		}
	}()
	var answers []string
	run := func() error {
		for i := 0; i < t.Pictures; i++ {
			if e := check(ctx); e != nil {
				return e
			}
			frames, e := lib.PictureFrames(ctx, q.Account, q.Login, q.Work, t, i)
			if e != nil {
				return e
			}
			if e = check(ctx); e != nil {
				return e
			}
			text, e := s.observe(ctx, cfg, frames, &task, check)
			if e != nil {
				return e
			}
			if strings.TrimSpace(text) == "" {
				return errors.New("图片识别没有返回内容")
			}
			label := "本条评论"
			if i < t.RootPictures {
				label = "主评论"
			}
			answers = append(answers, fmt.Sprintf("%s · 附件 %d（%d 帧）%s", label, i+1, len(frames), text))
		}
		if e := check(ctx); e != nil {
			return e
		}
		out.Text = strings.Join(answers, "\n")
		var disk string
		return s.record(name+".bin", &disk, func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			disk = out.Text
			return nil
		})
	}
	err = run()
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	if e = s.finishGeneration(ctx, &task, err); e != nil && err == nil {
		err = e
	}
	return out, err
}

func (s *reviewer) observe(ctx context.Context, cfg settings, frames []deepseek.Image, task *generation, check func(context.Context) error) (string, error) {
	if cfg.Source == "station" {
		r, err := s.station(ctx, cfg, workbenchlink.Request{Operation: "comment-vision", Revision: cfg.Revision, Frames: frames, ExpectedStation: task.Meter.StationRevision})
		task.Meter.Add(r.Meter)
		if err != nil {
			return "", err
		}
		if r.Meter.StationRevision != task.Meter.StationRevision {
			return "", errPictureStale
		}
		return r.Text, nil
	}
	client, e := cfg.client()
	if e != nil {
		return "", e
	}
	defer client.CloseIdleConnections()
	ctx = deepseek.WithUsageObserver(deepseek.WithRequestGuard(ctx, check), task.Meter.Observe)
	text, e := client.VisionWithBudget(ctx, workbenchlink.PictureInstruction, frames, 384)
	if e != nil {
		return "", errors.New("独立模型未能识别附件，请确认模型支持图像输入，未切换模型")
	}
	return text, nil
}
