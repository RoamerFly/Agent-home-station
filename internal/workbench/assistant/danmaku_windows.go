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
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

type danmakuLibrary interface {
	autoLibrary
	Danmaku(ctx context.Context, mid, login, work, month string, from, until int64) (string, []biliplatform.Danmaku, bool, error)
}
type dmRequest struct {
	Account string `json:"account"`
	Login   string `json:"login"`
	Action  string `json:"action"`
	ID      string `json:"id"`
	Month   string `json:"month"`
	Confirm string `json:"confirm"`
}
type dmBatch struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	Month       string `json:"month"`
	Reason      string `json:"reason"`
	Stopping    bool   `json:"stopping"`
	Works       int    `json:"works"`
	Scanned     int    `json:"scanned"`
	ScanErrors  int    `json:"scan_errors"`
	Limited     int    `json:"limited"`
	Total       int    `json:"total"`
	Skipped     int    `json:"skipped"`
	Liked       int    `json:"liked"`
	Already     int    `json:"already"`
	Pending     int    `json:"pending"`
	Failed      int    `json:"failed"`
	Unavailable int    `json:"unavailable"`
}

func (j dmBatch) active() bool         { return j.State == "scanning" || j.State == "liking" }
func (q reviewRequest) dmName() string { return "danmaku-" + q.journal() }
func (s *reviewer) dmStatus(q reviewRequest) (dmBatch, error) {
	var j dmBatch
	err := s.record(q.dmName(), &j, nil)
	if err != nil || j.ID == "" {
		return j, err
	}
	if j.active() {
		release, e := hostfile.TryLock(filepath.Join(s.dir, q.dmName()+".lock"))
		if e == nil {
			defer release()
			// Re-read after acquiring the lock. A worker could have just finished.
			j = dmBatch{}
			err = s.record(q.dmName(), &j, func() error {
				if j.active() {
					j.State = "partial"
					j.Reason = "上次补跑已中断。请核对执行回合，未提交的部分不会自动继续。"
				}
				return nil
			})
			if err != nil {
				return j, err
			}
		} else if !hostfile.IsLockBusy(e) {
			return j, errStorage
		}
	}
	// The delivery journal is authoritative, including ambiguous writes and
	// progress between two status polls. Never count an unconfirmed POST.
	book, e := s.localBook(q)
	if e != nil {
		return j, e
	}
	j.Liked, j.Already, j.Failed, j.Unavailable = 0, j.Skipped, 0, 0
	for _, r := range book.Rounds {
		if r.DMBatch != j.ID {
			continue
		}
		for _, item := range r.Items {
			switch item.status() {
			case "accepted":
				j.Liked++
			case "matched":
				j.Already++
			case "queued":
			case "unavailable":
				j.Unavailable++
			default:
				j.Failed++
			}
		}
	}
	j.Pending = max(0, j.Total-j.Liked-j.Already-j.Failed-j.Unavailable)
	if !j.active() {
		j.Failed += j.Pending
		j.Pending = 0
		if j.State == "completed" && (j.Failed+j.Unavailable+j.Limited+j.ScanErrors) > 0 {
			j.State = "partial"
		}
	}
	return j, nil
}

func (s *reviewer) registerDanmaku(mux *http.ServeMux, lib danmakuLibrary) {
	mux.HandleFunc("POST /api/danmaku", func(w http.ResponseWriter, r *http.Request) {
		var in dmRequest
		if !readRequest(r, &in) || !commentID.MatchString(in.Account) || in.Login == "" || !lib.CurrentLogin(in.Account, in.Login) {
			respond(w, nil, errConflict)
			return
		}
		q := reviewRequest{Account: in.Account, Login: in.Login}
		out, err := s.dmControl(r.Context(), lib, q, in)
		if !lib.CurrentLogin(in.Account, in.Login) {
			err = errChanged
		}
		respond(w, out, err)
	})
}

func (s *reviewer) dmControl(ctx context.Context, lib danmakuLibrary, q reviewRequest, in dmRequest) (any, error) {
	old, err := s.dmStatus(q)
	if err != nil {
		return nil, err
	}
	switch in.Action {
	case "read":
		if old.ID == "" {
			return map[string]any{}, nil
		}
		return map[string]any{"batch": old}, nil
	case "cancel":
		var disk dmBatch
		err = s.record(q.dmName(), &disk, func() error {
			if !disk.active() || disk.ID != in.ID {
				return errConflict
			}
			disk.Stopping = true
			disk.Reason = "正在停止，已提交的请求无法撤回。"
			return nil
		})
		old.Stopping, old.Reason = disk.Stopping, disk.Reason
		return map[string]any{"batch": old}, err
	case "preview", "start":
	default:
		return nil, errConflict
	}
	if old.active() {
		return nil, errors.New("已有弹幕补跑任务，请先停止或等待结束")
	}
	first, err := time.ParseInLocation("2006-01", in.Month, biliplatform.DanmakuZone)
	now := time.Now()
	if err != nil || first.After(now) || first.Year() < 1 {
		return nil, errors.New("请选择有效的弹幕月份")
	}
	cfg, err := s.read()
	if err != nil {
		return nil, err
	}
	v, err := s.interaction(q)
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal([]string{q.Account, q.Login, in.Month, old.ID, cfg.Revision, v.Revision})
	proof := fmt.Sprintf("%x", sha256.Sum256(data))
	if in.Action == "preview" {
		return map[string]string{"proof": proof, "keywords": v.Keywords}, nil
	}
	if in.Confirm != proof || ctx.Err() != nil || !lib.CurrentLogin(q.Account, q.Login) {
		return nil, errConflict
	}
	release, err := hostfile.TryLock(filepath.Join(s.dir, q.dmName()+".lock"))
	if err != nil {
		return nil, errDispatch
	}
	j := dmBatch{ID: rand.Text(), State: "scanning", Month: in.Month}
	var disk dmBatch
	err = s.record(q.dmName(), &disk, func() error {
		if disk.active() || disk.ID != old.ID {
			return errConflict
		}
		disk = j
		return nil
	})
	if err != nil {
		release()
		return nil, err
	}
	until := min(first.AddDate(0, 1, 0).Unix(), now.Unix()+1)
	go s.runDM(lib, q, j, v, cfg.Revision, first.Unix(), until, release)
	return map[string]any{"batch": j}, nil
}

type dmWork struct {
	q       reviewRequest
	aid     string
	rows    []biliplatform.Danmaku
	limited bool
}

func (s *reviewer) runDM(lib danmakuLibrary, q reviewRequest, j dmBatch, v interaction, revision string, from, until int64, release func()) {
	defer release()
	ctx, cancel := context.WithCancel(s.lifetime)
	defer cancel()
	check := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var cur dmBatch
		if e := s.record(q.dmName(), &cur, nil); e != nil {
			return e
		}
		if cur.ID != j.ID || !cur.active() || cur.Stopping {
			return context.Canceled
		}
		cfg, e := s.read()
		if e != nil || cfg.Revision != revision || !lib.CurrentLogin(q.Account, q.Login) {
			return errChanged
		}
		current, e := s.interaction(q)
		if e != nil || current.Revision != v.Revision {
			return errConflict
		}
		return nil
	}
	// Poll only the durable cancellation flag while a platform read is blocked.
	go func(id string) {
		tick := time.NewTicker(350 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				var cur dmBatch
				if s.record(q.dmName(), &cur, nil) != nil || cur.ID != id || cur.Stopping || !lib.CurrentLogin(q.Account, q.Login) {
					cancel()
					return
				}
			}
		}
	}(j.ID)
	save := func() error {
		var disk dmBatch
		return s.record(q.dmName(), &disk, func() error {
			if disk.ID != j.ID {
				return errConflict
			}
			if disk.Stopping {
				if j.active() {
					return context.Canceled
				}
				j.State = "cancelled"
				j.Reason = "已停止补跑，已提交的请求无法撤回。"
			}
			disk = j
			return nil
		})
	}
	run := func() error {
		if e := check(); e != nil {
			return e
		}
		works, e := lib.SyncVideos(ctx, q.Account, q.Login)
		if e != nil {
			return e
		}
		j.Works = len(works)
		if e = save(); e != nil {
			return e
		}
		var pending []dmWork
		words := strings.Fields(v.Keywords)
		for _, id := range works {
			if e = check(); e != nil {
				return e
			}
			w := dmWork{q: q}
			w.q.Work = id
			var rows []biliplatform.Danmaku
			w.aid, rows, w.limited, e = lib.Danmaku(ctx, q.Account, q.Login, id, j.Month, from, until)
			if e != nil {
				if ctx.Err() == nil {
					j.ScanErrors++
				}
				return e
			}
			if w.limited {
				j.Limited++
			}
			j.Scanned++
			for _, row := range rows {
				if !skipText(words, row.Text) {
					w.rows = append(w.rows, row)
				}
			}
			j.Total += len(w.rows)
			if len(w.rows) > 0 {
				pending = append(pending, w)
			}
			if e = save(); e != nil {
				return e
			}
		}
		j.State = "liking"
		if e = save(); e != nil {
			return e
		}
		for _, w := range pending {
			if e = check(); e != nil {
				return e
			}
			skipped, err := s.likeDM(ctx, lib, w, j.ID, revision, check)
			j.Skipped += skipped
			if err != nil {
				return err
			}
			if e = save(); e != nil {
				return e
			}
		}
		return nil
	}
	err := run()
	j.State = "completed"
	if err != nil {
		j.State = "partial"
		j.Reason = "补跑已停止。" + err.Error()
	}
	_ = save()
}

func (s *reviewer) likeDM(ctx context.Context, lib danmakuLibrary, w dmWork, batch, revision string, check func() error) (int, error) {
	q := w.q
	b, err := s.book(q)
	if err != nil {
		return 0, err
	}
	r := deliveryRound{Danmaku: true, DMBatch: batch, Automatic: batch == "", Batch: true, Operation: bilibili.Like, Work: q.Work, State: "running", Checked: time.Now().UnixMilli()}
	skipped := 0
	for _, event := range w.rows {
		switch b.shared.Get(q.Work, event.ID).Like {
		case "accepted":
			skipped++
			continue
		case "":
		default:
			return skipped, errors.New("有弹幕互动结果待核对，已停止重复提交")
		}
		t := bilibili.ReviewTarget{ID: event.ID, Created: event.Time, Text: event.Text, Author: "弹幕"}
		r.Items = append(r.Items, deliveryItem{Like: "queued", reviewRow: reviewRow{ReviewTarget: t}})
	}
	if len(r.Items) == 0 {
		return skipped, nil
	}
	if err = check(); err != nil {
		return skipped, err
	}
	_, err = s.startDelivery(ctx, lib, q, r, b, bilibili.ReviewSet{AID: w.aid, Checked: r.Checked}, revision, check)
	return skipped, err
}

func (s *reviewer) autoDM(ctx context.Context, lib autoLibrary, q reviewRequest, v interaction, end int64) error {
	dm, ok := lib.(danmakuLibrary)
	if !ok {
		return errConflict
	}
	from := max(v.DMSince, v.Through) + 1
	if from > end {
		return nil
	}
	aid, rows, limited, e := dm.Danmaku(ctx, q.Account, q.Login, q.Work, "", from, end+1)
	if e != nil {
		return e
	}
	if limited {
		return errors.New("部分弹幕无法核对，请在弹幕互动中补跑")
	}
	w := dmWork{q: q, aid: aid}
	words := strings.Fields(v.Keywords)
	for _, row := range rows {
		if !skipText(words, row.Text) {
			w.rows = append(w.rows, row)
		}
	}
	if len(w.rows) == 0 {
		return nil
	}
	_, e = s.likeDM(ctx, dm, w, "", v.Config, func() error { return s.currentInteraction(ctx, lib, q, v, false) })
	return e
}
