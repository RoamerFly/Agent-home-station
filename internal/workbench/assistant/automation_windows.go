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
	"unicode/utf8"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/creatorcoord"
	"wechat-bot/internal/workbenchlink"
)

type autoLibrary interface {
	deliveryLibrary
	SyncVideos(context.Context, string, string) ([]string, error)
	SyncComments(context.Context, string, string, string) error
}

type interactionView struct {
	Danmaku  bool   `json:"danmaku_likes"`
	Revision string `json:"revision"`
	Keywords string `json:"keywords"`
	Likes    bool   `json:"likes"`
	Replies  bool   `json:"replies"`
	Notice   string `json:"notice"`
	Next     int64  `json:"next"`
}
type interaction struct {
	interactionView
	Login, Config, Station, Persona         string
	UseReading, AllowPictures               bool
	DMSince, LikeSince, ReplySince, Through int64
}

type interactionRequest struct {
	Account  string `json:"account"`
	Login    string `json:"login"`
	Revision string `json:"revision"`
	Action   string `json:"action"`
	Key      string `json:"key"`
	Keywords string `json:"keywords"`
	Confirm  string `json:"confirm"`
}

func (q reviewRequest) controls() string { return "interaction-" + q.journal() }
func (s *reviewer) interaction(q reviewRequest) (interaction, error) {
	var v interaction
	err := s.record(q.controls(), &v, nil)
	return v, err
}
func (v interaction) active() bool { return v.Likes || v.Replies || v.Danmaku }
func (v *interaction) stop(reason string) {
	*v = interaction{interactionView: interactionView{Keywords: v.Keywords, Revision: rand.Text(), Notice: reason}}
}

func skipText(words []string, text string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

func (s *reviewer) registerInteraction(mux *http.ServeMux, lib autoLibrary) {
	mux.HandleFunc("POST /api/interaction", func(w http.ResponseWriter, r *http.Request) {
		var in interactionRequest
		if !readRequest(r, &in) || !commentID.MatchString(in.Account) || in.Login == "" || !lib.CurrentLogin(in.Account, in.Login) {
			respond(w, nil, errConflict)
			return
		}
		out, err := s.control(r.Context(), lib, in)
		if !lib.CurrentLogin(in.Account, in.Login) {
			err = errConflict
		}
		respond(w, out, err)
	})
}

func (s *reviewer) pinModel(ctx context.Context, cfg settings, v *interaction) (string, error) {
	if cfg.Revision == "" {
		return "", errors.New("请先保存 AI 设置")
	}
	if cfg.Source == "station" {
		info, e := s.station(ctx, cfg, workbenchlink.Request{Operation: "review-context", Revision: cfg.Revision, Inherit: cfg.Inherit})
		if e != nil || info.Meter.StationRevision == "" {
			return "", errors.New("请先核对工作站连接和授权")
		}
		v.Station, v.Persona = info.Meter.StationRevision, info.Meter.PersonaVersion
		v.UseReading, v.AllowPictures = info.WorkVideoAvailable && info.ReadingAvailable, info.VisionAvailable
		return "工作站 AI · " + info.Model, nil
	}
	if !cfg.public().Ready {
		return "", errors.New("请先核对独立 AI 设置")
	}
	v.Station, v.Persona = "", ""
	v.UseReading, v.AllowPictures = cfg.Provider == "compatible", cfg.Provider == "compatible"
	return "独立 AI · " + cfg.Model, nil
}

const interactionWindow = 30 * time.Minute

func (s *reviewer) control(ctx context.Context, lib autoLibrary, in interactionRequest) (any, error) {
	q := reviewRequest{Account: in.Account, Login: in.Login}
	old, err := s.interaction(q)
	if err != nil {
		return nil, err
	}
	cfg, err := s.read()
	if err != nil {
		return nil, err
	}
	lease := func() (func(), error) { return hostfile.TryLock(filepath.Join(s.dir, q.controls()+".lock")) }
	// A saved switch is never authority to resume after the owner process exits.
	if old.active() {
		free, e := lease()
		if e != nil && !hostfile.IsLockBusy(e) {
			return nil, errStorage
		}
		if free != nil {
			free()
		}
		if e == nil || old.Config != cfg.Revision || old.Login != q.Login {
			var disk interaction
			err = s.record(q.controls(), &disk, func() error {
				if disk.Revision != old.Revision {
					return errConflict
				}
				disk.stop("会话已结束或设置已变化。请重新确认自动互动。")
				return nil
			})
			if err != nil {
				return nil, err
			}
			old = disk
		}
	}
	if in.Action == "read" {
		return old.interactionView, nil
	}
	if in.Revision != old.Revision {
		return nil, errConflict
	}
	v := old
	now := time.Now().Unix()
	switch in.Action {
	case "keywords":
		if utf8.RuneCountInString(in.Keywords) > 1000 {
			return nil, errors.New("过滤关键词最多 1000 字")
		}
		v.Keywords = strings.Join(strings.Fields(in.Keywords), " ")
	case "enable", "preview", "disable":
		reply := in.Key == "replies"
		dm := in.Key == "danmaku"
		if dm {
			if _, ok := lib.(danmakuLibrary); !ok {
				return nil, errConflict
			}
		}
		if !dm && !reply && in.Key != "likes" {
			return nil, errConflict
		}
		enable := in.Action != "disable"
		if enable == (reply && old.Replies || dm && old.Danmaku || !reply && !dm && old.Likes) {
			return nil, errConflict
		}
		if enable {
			model := ""
			v.Config, v.Login = cfg.Revision, q.Login
			if reply {
				model, err = s.pinModel(ctx, cfg, &v)
				if err != nil {
					return nil, err
				}
			}
			data, _ := json.Marshal([]any{q.Account, q.Login, in.Key, v.Revision, v.Config, v.Station, v.Persona, v.UseReading, model})
			proof := fmt.Sprintf("%x", sha256.Sum256(data))
			if in.Action == "preview" {
				return map[string]string{"proof": proof, "model": model}, nil
			}
			if in.Confirm != proof {
				return nil, errConflict
			}
			if !old.active() {
				v.Next = now + int64(interactionWindow/time.Second)
			}
		}
		if dm {
			v.Danmaku, v.DMSince = enable, now
		} else if reply {
			v.Replies, v.ReplySince = enable, now
		} else {
			v.Likes, v.LikeSince = enable, now
		}
	default:
		return nil, errConflict
	}
	v.Notice = ""
	v.Revision = rand.Text()
	if !v.active() {
		v.stop("")
	}
	if !lib.CurrentLogin(q.Account, q.Login) || ctx.Err() != nil {
		return nil, errConflict
	}
	var release func()
	if !old.active() && v.active() {
		local, e := lease()
		if e != nil {
			return nil, errors.New("上次互动正在停止，请稍后再试")
		}
		account, e := creatorcoord.Claim(s.base, "bilibili", q.Account)
		if e != nil {
			local()
			return nil, e
		}
		release = func() { account(); local() }
	}
	var disk interaction
	err = s.record(q.controls(), &disk, func() error {
		if disk.Revision != old.Revision {
			return errConflict
		}
		// A worker may have advanced the window while confirmation was open.
		if old.active() && v.active() {
			v.Next, v.Through = disk.Next, disk.Through
		}
		disk = v
		return nil
	})
	if release != nil {
		if err != nil {
			release()
		} else {
			go s.automate(lib, q, release)
		}
	}
	return v.interactionView, err
}

func (s *reviewer) currentInteraction(ctx context.Context, lib autoLibrary, q reviewRequest, v interaction, checkStation bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	cur, err := s.interaction(q)
	if err != nil || cur.Revision != v.Revision || !cur.active() {
		return errConflict
	}
	cfg, err := s.read()
	if err != nil || cfg.Revision != v.Config || q.Login != v.Login || !lib.CurrentLogin(q.Account, q.Login) {
		return errChanged
	}
	if checkStation && v.Replies && cfg.Source == "station" {
		pin := v
		if _, err = s.pinModel(ctx, cfg, &pin); err != nil || pin.Station != v.Station || pin.Persona != v.Persona || v.UseReading && !pin.UseReading {
			return errChanged
		}
		// A remote check can outlive a local stop or source switch.
		return s.currentInteraction(ctx, lib, q, v, false)
	}
	return nil
}

// Exactly one desktop owns the lease. Any window can revoke it or change
// the filter. A failed or interrupted window is never replayed.
func (s *reviewer) automate(lib autoLibrary, q reviewRequest, release func()) {
	defer release()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.lifetime.Done():
			return
		case <-tick.C:
		}
		v, err := s.interaction(q)
		if err != nil || !v.active() || q.Login != v.Login {
			return
		}
		end := time.Now().Unix()
		due := end >= v.Next
		err = s.currentInteraction(s.lifetime, lib, q, v, due)
		if err == nil && !due {
			continue
		}
		var disk interaction
		if err == nil {
			err = s.record(q.controls(), &disk, func() error {
				if disk.Revision != v.Revision {
					return errConflict
				}
				disk.Through = end - 1
				disk.Next = end + int64(interactionWindow/time.Second)
				disk.Notice = "正在同步本人作品和互动…"
				return nil
			})
			if err == nil {
				err = s.scan(s.lifetime, lib, q, v, end-1)
			}
		}
		var next interaction
		_ = s.record(q.controls(), &next, func() error {
			if next.Revision != v.Revision {
				return errConflict
			}
			if err != nil {
				next.stop("自动互动已停止，请核对执行回合和设置。" + err.Error())
			} else {
				next.Notice = "上次检查已结束。"
			}
			return nil
		})
		if !next.active() {
			return
		}
	}
}

func (s *reviewer) scan(parent context.Context, lib autoLibrary, q reviewRequest, v interaction, end int64) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if s.currentInteraction(ctx, lib, q, v, false) != nil {
					cancel()
					return
				}
			}
		}
	}()
	works, err := lib.SyncVideos(ctx, q.Account, q.Login)
	if err != nil {
		return err
	}
	for i, id := range works {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		work := q
		work.Work = id
		if err = s.currentInteraction(ctx, lib, work, v, false); err != nil {
			return err
		}
		if v.Danmaku {
			if err = s.autoDM(ctx, lib, work, v, end); err != nil {
				return err
			}
			if !v.Likes && !v.Replies {
				continue
			}
		}
		if err = lib.SyncComments(ctx, q.Account, q.Login, id); err != nil {
			return err
		}
		set, e := s.lib.Review(ctx, q.Account, q.Login, id)
		if e != nil {
			return e
		}
		if e = s.interact(ctx, lib, work, v, set, end); e != nil {
			return e
		}
	}
	return nil
}

func (s *reviewer) interact(ctx context.Context, lib autoLibrary, q reviewRequest, v interaction, set bilibili.ReviewSet, end int64) error {
	words := strings.Fields(v.Keywords)
	eligible := func(t bilibili.ReviewTarget, since int64) bool {
		return t.Created > max(since, v.Through) && t.Created <= end && t.Identity != "" && q.target(t.ID).valid() && !skipText(words, t.Text)
	}
	for _, op := range []string{bilibili.Like, ""} {
		if op == "" && !v.Replies || op != "" && !v.Likes {
			continue
		}
		b, err := s.book(q)
		if err != nil {
			return err
		}
		var reading replyReading
		r := deliveryRound{Automatic: true, Batch: true, Operation: op, Work: q.Work, State: "running", Checked: set.Checked}
		if op != "" {
			var candidates []bilibili.ReactionTarget
			for _, t := range set.Reactions {
				if eligible(t.ReviewTarget, v.LikeSince) && s.includePicture(q, &t.ReviewTarget, v.Config, v.Station) && b.shared.Get(q.Work, t.ID).Like == "" {
					candidates = append(candidates, t)
				}
			}
			r.Items, err = b.planReactions(deliveryRequest{reviewRequest: q, Operation: op}, bilibili.ReviewSet{Checked: set.Checked, Reactions: candidates})
			if errors.Is(err, errNoLikes) {
				continue
			}
			if err != nil {
				return err
			}
		} else {
			reading, err = s.reading(q, set, v)
			if err != nil {
				return err
			}
			r.Items, err = s.autoReplies(ctx, lib, q, v, set, b, reading, func(t bilibili.ReviewTarget) bool { return eligible(t, v.ReplySince) })
			if err != nil {
				return err
			}
		}
		if len(r.Items) == 0 {
			continue
		}
		check := func() error {
			if err := s.currentInteraction(ctx, lib, q, v, op == ""); err != nil {
				return err
			}
			return s.checkReading(q, set, v, reading)
		}
		if err = check(); err != nil {
			return err
		}
		if _, err = s.startDelivery(ctx, lib, q, r, b, set, v.Config, check); err != nil {
			return err
		}
	}
	return nil
}

func (s *reviewer) autoReplies(ctx context.Context, lib autoLibrary, q reviewRequest, v interaction, set bilibili.ReviewSet, b deliveryBook, reading replyReading, eligible func(bilibili.ReviewTarget) bool) ([]deliveryItem, error) {
	release, err := s.lease(q)
	if err != nil {
		return nil, errReviewBusy
	}
	defer release()
	blocked := b.blocked(q.Work)
	var items []deliveryItem
	for _, t := range set.Items {
		if blocked[t.ID] || !eligible(t) || !s.includePicture(q, &t, v.Config, v.Station) {
			continue
		}
		target := q.target(t.ID)
		d, err := s.draft(target, nil)
		if err != nil {
			return nil, err
		}
		// Even an intentionally cleared draft belongs to the human reviewer.
		if d.Revision != "" || d.Text != "" {
			continue
		}
		if err = s.currentInteraction(ctx, lib, q, v, true); err != nil {
			return nil, err
		}
		if !s.lib.ReviewCurrent(ctx, q.Account, q.Login, q.Work, set) {
			return nil, errReviewStale
		}
		call, stop := context.WithTimeout(ctx, 5*time.Minute)
		answer, e := s.replyDraft(call, q, set, t, v, reading)
		stop()
		if e != nil {
			return nil, e
		}
		if strings.TrimSpace(answer.Text) == "" || len(answer.Text) > 12000 {
			return nil, errors.New("自动回复为空或过长")
		}
		items = append(items, deliveryItem{reviewRow: reviewRow{t, answer.Text, d.Revision}, Outcome: bilibili.Outcome{State: "queued"}})
	}
	return items, nil
}
