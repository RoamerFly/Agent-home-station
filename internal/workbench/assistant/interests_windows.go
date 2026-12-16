package assistant

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbenchlink"
)

type interestLibrary interface {
	RecentWorks(context.Context, string, string, int) ([]workbenchlink.InterestWork, int64, error)
}
type interestInput struct {
	reviewRequest
	Limit int `json:"limit"`
}
type interestReport struct {
	WorkIDs    []string  `json:"work_ids"`
	Recognized int       `json:"recognized"`
	Model      string    `json:"model"`
	Proof      string    `json:"proof"`
	Analysis   string    `json:"analysis"`
	UpdatedAt  time.Time `json:"updated_at"`
	Limit      int       `json:"limit"`
}

func (s *reviewer) registerInterests(mux *http.ServeMux, lib interestLibrary) {
	mux.HandleFunc("POST /api/interests", func(w http.ResponseWriter, r *http.Request) {
		var q interestInput
		if !readRequest(r, &q) || q.Work != "" || q.Login == "" || !commentID.MatchString(q.Account) || !s.allowed(q.target("")) || q.Limit < 1 || q.Limit > 50 {
			respond(w, nil, errors.New("请选择本人账号最近 1 至 50 件作品"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		stop := context.AfterFunc(s.lifetime, cancel)
		defer stop()
		out, e := s.interests(ctx, lib, q)
		respond(w, out, e)
	})
}

func (s *reviewer) interests(ctx context.Context, lib interestLibrary, in interestInput) (interestReport, error) {
	var out interestReport
	q := in.reviewRequest
	cfg, e := s.read()
	if e != nil || cfg.Revision == "" {
		return out, errChanged
	}
	station, model := "", cfg.Model
	allowObservation := cfg.Source == "independent"
	status := func(ctx context.Context) (workbenchlink.Reply, error) {
		return s.station(ctx, cfg, workbenchlink.Request{Operation: "review-context", Revision: cfg.Revision})
	}
	if cfg.Source == "station" {
		info, e := status(ctx)
		if e != nil {
			return out, e
		}
		if !info.InterestsAvailable || info.Meter.StationRevision == "" {
			return out, errors.New("请先升级配套工作站再分析创作兴趣")
		}
		station, model, allowObservation = info.Meter.StationRevision, info.Model, info.WorkVideoAvailable
		out.Model = "工作站 AI · " + model
	} else {
		if cfg.Source != "independent" || !cfg.public().Ready {
			return out, errChanged
		}
		out.Model = "独立 AI · " + model
	}
	scope := videoHash("interests-v1", q.Account, q.Login, cfg.Revision, station)
	latest := "creative-" + scope + ".bin"
	if q.Action == "cached" {
		if e = s.record(latest, &out, nil); e != nil || out.Analysis == "" {
			return out, e
		}
		if out.Limit < 1 || out.Limit > 50 {
			return interestReport{}, errStorage
		}
		in.Limit = out.Limit
	}
	works, at, e := lib.RecentWorks(ctx, q.Account, q.Login, in.Limit)
	if e != nil {
		return interestReport{}, e
	}
	check := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, err := s.read()
		if err != nil || cfg != current {
			return errChanged
		}
		_, stamp, err := lib.RecentWorks(ctx, q.Account, q.Login, in.Limit)
		if err != nil || stamp != at {
			return errChanged
		}
		return nil
	}
	confirm := func(ctx context.Context) error {
		if err := check(ctx); err != nil {
			return err
		}
		if station != "" {
			info, err := status(ctx)
			if err != nil {
				return err
			}
			if info.Meter.StationRevision != station || info.WorkVideoAvailable != allowObservation || !info.InterestsAvailable {
				return errChanged
			}
		}
		return nil
	}
	out.WorkIDs = nil
	out.Recognized = 0
	out.Limit = in.Limit
	for i, item := range works {
		out.WorkIDs = append(out.WorkIDs, item.ID)
		if !allowObservation {
			continue
		}
		key := observationKey(q.Account, q.Login, item.ID, item.AID, item.Title, item.Description, cfg.Revision, station)
		var cached videoObservation
		if e = s.record("frames-"+key+".bin", &cached, nil); e != nil {
			return interestReport{}, e
		}
		if cached.Summary != "" {
			works[i].Observation = cached.Summary
			out.Recognized++
		}
	}
	proof := videoHash(scope, works)
	if q.Action == "cached" {
		if out.Proof != proof {
			return interestReport{}, nil
		}
		return out, check(ctx)
	}
	messages := workbenchlink.InterestMessages(works, allowObservation)
	if len(messages) == 0 {
		return out, errors.New("作品资料过长，请减少最近作品数")
	}
	out.Proof = proof
	name := "interests-" + proof + ".bin"
	if q.Action == "preview" || q.Action == "analyze" && q.Confirm == proof {
		if e = s.record(name, &out, nil); e != nil {
			return out, e
		}
		if q.Action == "preview" || out.Analysis != "" {
			return out, check(ctx)
		}
	} else {
		return out, errChanged
	}
	unlock, err := hostfile.TryLock(filepath.Join(s.dir, "creative-"+scope+".lock"))
	if err != nil {
		return out, errors.New("此账号正在分析创作兴趣")
	}
	defer unlock()
	if e = s.record(name, &out, nil); e != nil || out.Analysis != "" {
		return out, e
	}
	if e = confirm(ctx); e != nil {
		return out, e
	}
	ctx, cancel := watchWork(ctx, check)
	defer cancel(nil)
	run := s.workRunner(ctx, q, cfg, station, model, check, confirm)
	text, e := run("interests", workbenchlink.Request{Operation: "work-interests", Interests: works}, func(ctx context.Context, c *deepseek.Client) (string, error) {
		return c.Chat(ctx, workbenchlink.InterestInstruction, messages)
	})
	if e != nil {
		return out, e
	}
	if len(text) > 48<<10 || strings.TrimSpace(text) == "" {
		return out, errors.New("创作兴趣报告为空或过长")
	}
	out.Analysis = text
	out.UpdatedAt = time.Now().UTC()
	for _, file := range []string{name, latest} {
		var disk interestReport
		if e = s.record(file, &disk, func() error { disk = out; return ctx.Err() }); e != nil {
			return out, e
		}
	}
	return out, confirm(ctx)
}
