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

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/reviewdata"
	"wechat-bot/internal/workbenchlink"
)

type dyDeliveryRequest struct {
	Action, Login, Work, Job, Confirm, Operation string
	Drafts                                       []selection
}
type dyDeliveryRow struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	Text   string `json:"text"`
	Draft  string `json:"draft"`
	State  string `json:"state"`
	Remote string `json:"reply_id,omitempty"`
	Reason string `json:"reason,omitempty"`
}
type dyDelivery struct {
	Operation string          `json:"operation,omitempty"`
	Skipped   map[string]int  `json:"skipped,omitempty"`
	ID        string          `json:"id"`
	Work      string          `json:"work_id"`
	Title     string          `json:"title"`
	Start     time.Time       `json:"start"`
	State     string          `json:"state"`
	Items     []dyDeliveryRow `json:"items"`
	Stopping  bool            `json:"stopping"`
}
type dyLedger struct {
	Rounds []dyDelivery `json:"rounds"`
}
type dyService struct {
	*reviewer
	desktop douyinLibrary
}

func (s *Store) registerDouyinReview(life context.Context, mux *http.ServeMux, lib douyinLibrary) {
	svc := dyService{&reviewer{s, lib, life}, lib}
	mux.HandleFunc("POST /api/interaction", func(w http.ResponseWriter, r *http.Request) {
		var in dyFilterRequest
		if !readRequest(r, &in) || in.Login == "" {
			respond(w, nil, errConflict)
			return
		}
		owner, e := lib.ChatOwner(in.Login)
		q := reviewRequest{Account: owner, Login: in.Login}
		if e != nil || owner == "" || !s.allowed(q.target("1")) {
			respond(w, nil, errConflict)
			return
		}
		out, e := svc.filter(q, in)
		if !lib.ChatAccount(owner, in.Login) || !s.allowed(q.target("1")) {
			e = errConflict
		}
		respond(w, out, e)
	})
	mux.HandleFunc("POST /api/review", func(w http.ResponseWriter, r *http.Request) {
		var q reviewRequest
		if !readRequest(r, &q) || !commentID.MatchString(q.Work) || q.Account != "" || q.Login == "" {
			respond(w, nil, errReviewStale)
			return
		}
		owner, err := lib.ChatOwner(q.Login)
		if err != nil || owner == "" {
			respond(w, nil, errReviewStale)
			return
		}
		q.Account = owner
		out, e := svc.handle(r.Context(), q)
		if !lib.ChatAccount(owner, q.Login) || !s.allowed(q.target("1")) {
			e = errReviewStale
		}
		respond(w, out, e)
	})
	mux.HandleFunc("POST /api/delivery", func(w http.ResponseWriter, r *http.Request) {
		var in dyDeliveryRequest
		if !readRequest(r, &in) || in.Login == "" {
			respond(w, nil, errReviewStale)
			return
		}
		owner, err := lib.ChatOwner(in.Login)
		if err != nil || owner == "" {
			respond(w, nil, errReviewStale)
			return
		}
		q := reviewRequest{Account: owner, Login: in.Login, Work: in.Work}
		if !s.allowed(q.target("1")) {
			respond(w, nil, errReviewStale)
			return
		}
		out, e := svc.deliver(r.Context(), q, in)
		if !lib.ChatAccount(owner, q.Login) || !s.allowed(q.target("1")) {
			e = errReviewStale
		}
		respond(w, out, e)
	})
}

// DouyinFiltered reads the same encrypted account rules as batch review.
// The caller supplies the authenticated owner, never a request field.
func (s *Store) DouyinFiltered(owner, body string) (bool, error) {
	if s.app != "douyin" || owner == "" {
		return true, errConflict
	}
	var v interaction
	if err := s.record((reviewRequest{Account: owner}).controls(), &v, nil); err != nil {
		return true, err
	}
	return skipText(strings.Fields(v.Keywords), body), nil
}

type dyFilterRequest struct {
	Action, Login, Revision string
	Keywords                *string
}

// Account comes only from the current desktop session. Editing the filter
// never grants a permission, selects a model, or starts an interaction.
func (s dyService) filter(q reviewRequest, in dyFilterRequest) (interactionView, error) {
	var disk interaction
	var change func() error
	switch in.Action {
	case "read":
		if in.Keywords != nil {
			return interactionView{}, errConflict
		}
	case "keywords":
		if in.Keywords == nil {
			return interactionView{}, errConflict
		}
		normalized := strings.Join(strings.Fields(*in.Keywords), " ")
		change = func() error {
			if disk.Revision != in.Revision {
				return errConflict
			}
			if disk.Keywords != normalized {
				disk.Keywords = normalized
				disk.Revision = rand.Text()
			}
			return nil
		}
	default:
		return interactionView{}, errConflict
	}
	err := s.record(q.controls(), &disk, change)
	return disk.interactionView, err
}

var errFilterChanged = errors.New("过滤关键词已变化，请重新核对本批评论")

func (s dyService) checkFilter(q reviewRequest, j reviewJob) error {
	v, e := s.interaction(q)
	if e != nil {
		return e
	}
	if !s.sameFilter(j.Scope, v) {
		return errFilterChanged
	}
	return nil
}

func (s dyService) deliveryLease(q reviewRequest) (func(), error) {
	return hostfile.TryLock(filepath.Join(s.dir, "douyin-"+q.journal()+".lock"))
}
func (s dyService) ledger(q reviewRequest, edit func(*dyLedger) error) (dyLedger, error) {
	var book dyLedger
	var update func() error
	if edit != nil {
		update = func() error { return edit(&book) }
	}
	err := s.record("douyin-"+q.journal(), &book, update)
	return book, err
}
func (s dyService) finishRound(d *dyDelivery, state string) {
	d.State = state
	for i := range d.Items {
		switch d.Items[i].State {
		case "queued":
			d.Items[i].State = "cancelled"
		case "submitting":
			d.Items[i].State = "uncertain"
		}
	}
}
func (s dyService) rounds(q reviewRequest) (dyLedger, error) {
	b, e := s.ledger(q, nil)
	if e != nil || len(b.Rounds) == 0 || b.Rounds[0].State != "running" {
		return b, e
	}
	release, e := s.deliveryLease(q)
	if hostfile.IsLockBusy(e) {
		return b, nil
	}
	if e != nil {
		return b, errStorage
	}
	defer release()
	return s.ledger(q, func(current *dyLedger) error {
		if len(current.Rounds) > 0 && current.Rounds[0].State == "running" {
			s.finishRound(&current.Rounds[0], "interrupted")
		}
		return nil
	})
}
func (s dyService) changeRound(q reviewRequest, id string, fn func(*dyDelivery) error) error {
	_, e := s.ledger(q, func(b *dyLedger) error {
		if len(b.Rounds) == 0 || b.Rounds[0].ID != id || b.Rounds[0].State != "running" {
			return errConflict
		}
		return fn(&b.Rounds[0])
	})
	return e
}
func (s dyService) scope(ctx context.Context, q reviewRequest, j reviewJob) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	cfg, e := s.read()
	if e != nil || cfg.Revision != j.Scope.Revision || j.Scope.Login != q.Login || !s.desktop.CanReply(q.Account, q.Login) {
		return errReviewStale
	}
	if cfg.Source == "station" {
		info, e := s.station(ctx, cfg, workbenchlink.Request{Operation: "review-context", Revision: cfg.Revision, Inherit: cfg.Inherit})
		if e != nil || info.Meter.StationRevision == "" || info.Meter.StationRevision != j.Scope.Station || info.Meter.PersonaVersion != j.Scope.Persona {
			return errReviewStale
		}
	}
	return nil
}
func (s dyService) deliver(ctx context.Context, q reviewRequest, in dyDeliveryRequest) (any, error) {
	b, e := s.rounds(q)
	if e != nil {
		return nil, e
	}
	switch in.Action {
	case "list":
		return b, nil
	case "cancel":
		return true, s.changeRound(q, in.Job, func(d *dyDelivery) error { d.Stopping = true; return nil })
	case "preview", "start":
	default:
		return nil, errConflict
	}
	likes := in.Operation == "like"
	if !commentID.MatchString(q.Work) || (likes && (len(in.Drafts) != 0 || in.Job != "")) || (!likes && (in.Operation != "" || len(in.Drafts) == 0)) {
		return nil, errConflict
	}
	if len(b.Rounds) > 0 && b.Rounds[0].State == "running" {
		return nil, errors.New("已有互动任务，请在执行回合查看进度")
	}
	filter, e := s.interaction(q)
	if e != nil {
		return nil, e
	}
	words := strings.Fields(filter.Keywords)
	var j reviewJob
	var set reviewdata.ReviewSet
	var round dyDelivery
	if likes {
		var skipped map[string]int
		set, skipped, e = s.desktop.LikeReview(ctx, q.Account, q.Login, q.Work)
		if e != nil {
			return nil, e
		}
		if skipped == nil {
			skipped = map[string]int{}
		}
		j.Scope.Keywords, j.Scope.FilterRevision = filter.Keywords, filter.Revision
		round = dyDelivery{Operation: "like", Work: q.Work, Title: set.Title, State: "running", Skipped: skipped}
		for _, t := range set.Items {
			if skipText(words, t.Text) {
				skipped["filtered"]++
				continue
			}
			round.Items = append(round.Items, dyDeliveryRow{ID: t.ID, Author: t.Author, Text: t.Text, State: "queued"})
			in.Drafts = append(in.Drafts, selection{ID: t.ID, Version: t.Keys})
		}
		j.Scope.Snapshot = set.Snapshot
	} else {
		j, e = s.status(q)
		if e != nil || j.ID == "" || j.ID != in.Job || j.State == "running" || s.scope(ctx, q, j) != nil {
			return nil, errReviewStale
		}
		if !s.sameFilter(j.Scope, filter) {
			return nil, errFilterChanged
		}
		set, e = s.desktop.Review(ctx, q.Account, q.Login, q.Work)
		if e != nil || set.Snapshot != j.Scope.Snapshot {
			return nil, errReviewStale
		}
		allowed := map[string]bool{}
		for _, id := range j.IDs {
			allowed[id] = true
		}
		round = dyDelivery{Work: q.Work, Title: set.Title, State: "running"}
		for _, sel := range in.Drafts {
			t, ok := set.Targets[sel.ID]
			if !ok || !allowed[sel.ID] || sel.Version == "" {
				return nil, errReviewStale
			}
			if skipText(words, t.Text) {
				return nil, errFilterChanged
			}
			delete(allowed, sel.ID)
			d, e := s.draft(q.target(sel.ID), nil)
			if e != nil || d.Revision != sel.Version || strings.TrimSpace(d.Text) == "" {
				return nil, errConflict
			}
			round.Items = append(round.Items, dyDeliveryRow{ID: t.ID, Author: t.Author, Text: t.Text, Draft: d.Text, State: "queued"})
		}
	}
	head := ""
	if len(b.Rounds) > 0 {
		head = b.Rounds[0].ID
	}
	raw, _ := json.Marshal([]any{head, q.Account, q.Login, j.ID, j.Scope, in.Drafts, round})
	proof := fmt.Sprintf("%x", sha256.Sum256(raw))
	if in.Action == "preview" {
		return map[string]any{"proof": proof, "round": round}, nil
	}
	if in.Confirm != proof || len(round.Items) == 0 {
		return nil, errConflict
	}
	release, e := s.deliveryLease(q)
	if e != nil {
		return nil, errConflict
	}
	unlock, e := s.lease(q)
	if e != nil {
		release()
		return nil, errReviewBusy
	}
	both := func() { unlock(); release() }
	if likes {
		if !s.desktop.CanLike(q.Account, q.Login) {
			both()
			return nil, errReviewStale
		}
	} else if now, err := s.status(q); err != nil || now.ID != j.ID {
		both()
		return nil, errReviewStale
	}
	if e = s.checkFilter(q, j); e != nil {
		both()
		return nil, e
	}
	round.ID, round.Start = rand.Text(), time.Now().UTC()
	_, e = s.ledger(q, func(now *dyLedger) error {
		if len(now.Rounds) != len(b.Rounds) || len(now.Rounds) > 0 && now.Rounds[0].ID != head {
			return errConflict
		}
		now.Rounds = append([]dyDelivery{round}, now.Rounds...)
		return nil
	})
	if e != nil {
		both()
		return nil, e
	}
	go s.send(q, j, likes, round.ID, in.Drafts, set, both)
	return round, nil
}

func (s dyService) send(q reviewRequest, j reviewJob, likes bool, id string, rows []selection, set reviewdata.ReviewSet, release func()) {
	defer release()
	final := "completed"
	check := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if likes {
			if !s.desktop.CanLike(q.Account, q.Login) {
				return errReviewStale
			}
		} else if e := s.scope(ctx, q, j); e != nil {
			return e
		}
		return s.checkFilter(q, j)
	}
	for i, sel := range rows {
		if check(s.lifetime) != nil {
			final = "changed"
			break
		}
		if e := s.changeRound(q, id, func(d *dyDelivery) error {
			if d.Stopping {
				return context.Canceled
			}
			d.Items[i].State = "submitting"
			return nil
		}); e != nil {
			final = "cancelled"
			break
		}
		var guardErr error
		before := func(call context.Context) error {
			if guardErr = check(call); guardErr != nil {
				return guardErr
			}
			b, e := s.ledger(q, nil)
			if e != nil || len(b.Rounds) == 0 || b.Rounds[0].ID != id || b.Rounds[0].Stopping || b.Rounds[0].State != "running" {
				guardErr = context.Canceled
			}
			return guardErr
		}
		var state, remote string
		var err error
		if likes {
			state, err = s.desktop.SubmitReviewedLike(s.lifetime, q.Account, q.Login, q.Work, set.Targets[sel.ID], before)
		} else {
			state, remote, err = s.desktop.SubmitReviewed(s.lifetime, q.Account, q.Login, q.Work, set.Targets[sel.ID], sel.Version, before)
		}
		reason := ""
		if err != nil {
			state, reason = "failed", err.Error()
			if guardErr != nil {
				state, reason = "cancelled", "提交前已停止"
				if errors.Is(guardErr, errFilterChanged) {
					reason = guardErr.Error()
				}
				if errors.Is(guardErr, context.Canceled) {
					final = "cancelled"
				} else {
					final = "changed"
				}
			}
		}
		if e := s.changeRound(q, id, func(d *dyDelivery) error {
			row := &d.Items[i]
			row.State, row.Remote, row.Reason = state, remote, reason
			return nil
		}); e != nil {
			return
		}
		if likes && (state == "liked" || state == "already" || state == "skipped") {
			continue
		}
		if state != "accepted" {
			if final == "completed" {
				final = "partial"
			}
			break
		}
	}
	_ = s.changeRound(q, id, func(d *dyDelivery) error { s.finishRound(d, final); return nil })
}
