package assistant

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbenchlink"
)

type ReviewLibrary interface {
	Review(ctx context.Context, mid, revision, id string) (bilibili.ReviewSet, error)
	ReviewCurrent(ctx context.Context, mid, revision, id string, set bilibili.ReviewSet) bool
}

type reviewRequest struct {
	CommentID string `json:"comment_id"`
	Ignored   *bool  `json:"ignored"`
	Action    string `json:"action"`
	Work      string `json:"work"`
	Account   string `json:"account"`
	Login     string `json:"login"`
	Previous  string `json:"previous"`
	Confirm   string `json:"confirm"`
	Resume    bool   `json:"resume"`
}

func (q reviewRequest) target(id string) Target {
	return Target{Scope: "account", Account: q.Account, Work: q.Work, ID: id}
}
func (q reviewRequest) name() string { return "review-" + q.target("").digest() }

type reviewStatus struct {
	Filtered  int    `json:"filtered,omitempty"`
	Reading   bool   `json:"reading,omitempty"`
	Unseen    int    `json:"unseen,omitempty"`
	ID        string `json:"id"`
	State     string `json:"state"`
	Phase     string `json:"phase"`
	Processed int    `json:"processed"`
	Total     int    `json:"total"`
	Notice    string `json:"notice,omitempty"`
	Stopping  bool   `json:"stopping,omitempty"`
	Source    string `json:"source"`
	Model     string `json:"model"`
}
type reviewScope struct {
	FilterRevision                          string
	Snapshot                                string
	ReadingProof                            string
	Keywords                                string
	Revision, Station, Persona, Login, Note string
	Checked                                 int64
}
type reviewJob struct {
	reading replyReading
	reviewStatus
	Scope reviewScope
	IDs   []string
	// The target and reserved draft revision are durable before contacting the model.
	PendingID, PendingRevision string
}
type reviewRow struct {
	bilibili.ReviewTarget
	Draft   string `json:"draft"`
	Version string `json:"version"`
}
type reviewResult struct {
	IgnoredIDs []string      `json:"ignored_ids,omitempty"`
	Job        *reviewStatus `json:"job,omitempty"`
	Items      []reviewRow   `json:"items,omitempty"`
	Proof      string        `json:"proof,omitempty"`
	Unknown    int           `json:"unknown,omitempty"`
}

type reviewer struct {
	*Store
	lib      ReviewLibrary
	lifetime context.Context
}

func (s *Store) RegisterReview(ctx context.Context, mux *http.ServeMux, lib ReviewLibrary) {
	svc := &reviewer{s, lib, ctx}
	if source, ok := lib.(interestLibrary); ok {
		svc.registerInterests(mux, source)
	}
	if source, ok := lib.(videoLibrary); ok {
		svc.registerUnderstanding(mux, source)
		svc.registerWorkDraft(mux)
	}
	if pictures, ok := lib.(pictureLibrary); ok {
		svc.registerPictures(mux, pictures)
	}
	if drafts, ok := lib.(draftLibrary); ok {
		svc.registerSavedDrafts(mux, drafts)
	}
	if chat, ok := lib.(chatLibrary); ok {
		s.registerChat(ctx, mux, chat)
	}
	if delivery, ok := lib.(deliveryLibrary); ok {
		svc.registerDelivery(mux, delivery)
		if auto, ok := lib.(autoLibrary); ok {
			svc.registerInteraction(mux, auto)
			if dm, ok := auto.(danmakuLibrary); ok {
				svc.registerDanmaku(mux, dm)
			}
		}
	}
	mux.HandleFunc("POST /api/review", func(w http.ResponseWriter, r *http.Request) {
		var q reviewRequest
		if !readRequest(r, &q) || !q.target("1").validDraft() || q.Login == "" {
			http.Error(w, "请重新选择账号和作品", 400)
			return
		}
		out, err := svc.handle(r.Context(), q)
		if err == nil && !s.allowed(q.target("1")) {
			err = errChanged
		}
		respond(w, out, err)
	})
}

var errReviewStale = errors.New("账号、模型、评论、备注或作品解读已变化，请核对后重新点「一键回复」。已保存草稿会保留")
var errReviewBusy = errors.New("这件作品已有生成任务，请刷新查看进度")

func (s *reviewer) lease(q reviewRequest) (func(), error) {
	return hostfile.TryLock(filepath.Join(s.dir, q.name()+".lock"))
}

func (s *reviewer) change(q reviewRequest, id string, fn func(*reviewJob)) error {
	var j reviewJob
	return s.record(q.name()+".bin", &j, func() error {
		if j.ID != id || j.State != "running" {
			return errConflict
		}
		fn(&j)
		return nil
	})
}

// A lease belongs to a process, not a page. Reloading reconnects. A crash
// releases the lease, leaving durable drafts and no automatic model retry.
func (s *reviewer) status(q reviewRequest) (reviewJob, error) {
	var j reviewJob
	err := s.record(q.name()+".bin", &j, nil)
	if err != nil || j.State != "running" {
		return j, err
	}
	release, err := s.lease(q)
	if hostfile.IsLockBusy(err) {
		return j, nil
	}
	if err != nil {
		return j, errStorage
	}
	defer release()
	j, err = s.finishReview(q, j.ID, nil, true)
	if errors.Is(err, errConflict) {
		err = s.record(q.name()+".bin", &j, nil)
	}
	return j, err
}

func (s *reviewer) sameFilter(scope reviewScope, v interaction) bool {
	return v.Keywords == scope.Keywords && (s.app != "douyin" || scope.FilterRevision == v.Revision)
}

// Use the same immutable settings for candidate selection and confirmation.
func (s *reviewer) rows(q reviewRequest, set bilibili.ReviewSet, ids []string, words []string) ([]reviewRow, error) {
	included := make(map[string]bool, len(ids))
	for _, id := range ids {
		included[id] = true
	}
	var blocked map[string]bool
	if s.app != "douyin" {
		b, err := s.book(q)
		if err != nil {
			return nil, err
		}
		blocked = b.blocked(q.Work)
	}
	var rows []reviewRow
	for _, item := range set.Items {
		if blocked[item.ID] || skipText(words, item.Text) {
			continue
		}
		if ids != nil && !included[item.ID] {
			continue
		}
		// A matching parent is omitted even when the child itself is eligible.
		if s.app == "douyin" && skipText(words, item.RootText) {
			item.RootText = ""
		}
		d, err := s.draft(q.target(item.ID), nil)
		if err != nil {
			return nil, err
		}
		rows = append(rows, reviewRow{item, d.Text, d.Revision})
	}
	return rows, nil
}

// Keep dynamic text out of the job record while binding confirmation and
// resume to the same post, discussion area and displayed local snapshot.
func (q reviewRequest) reviewSnapshot(set bilibili.ReviewSet) string {
	if !q.target("1").dynamicDraft() {
		return set.Snapshot
	}
	return videoHash(q.Work, set.Snapshot, set.CatalogAt, set.DetailAt, set.AID, set.AreaType, set.Title, set.Description)
}

func (s *reviewer) plan(ctx context.Context, q reviewRequest, old reviewJob, set bilibili.ReviewSet) (reviewJob, []reviewRow, string, error) {
	var j reviewJob
	cfg, err := s.read()
	if err != nil {
		return j, nil, "", err
	}
	if cfg.Revision == "" {
		return j, nil, "", errors.New("请先在「角色及设置」保存 AI 来源")
	}
	filter, e := s.interaction(q)
	if e != nil {
		return j, nil, "", e
	}
	j.Scope = reviewScope{Snapshot: q.reviewSnapshot(set), Keywords: filter.Keywords, Revision: cfg.Revision, Login: q.Login, Note: set.NoteVersion, Checked: set.Checked}
	words := strings.Fields(filter.Keywords)
	if s.app == "douyin" {
		j.Scope.FilterRevision = filter.Revision
		for _, t := range set.Items {
			if skipText(words, t.Text) {
				j.Filtered++
			}
		}
	}
	if q.Resume && (old.Scope.Revision != cfg.Revision || old.Scope.Login != q.Login || old.Scope.Checked != set.Checked || old.Scope.Note != set.NoteVersion) {
		return j, nil, "", errReviewStale
	}
	pin := interaction{Config: cfg.Revision, UseReading: cfg.Provider == "compatible"}
	j.Source, j.Model = cfg.Source, cfg.Model
	if cfg.Source == "station" {
		info, e := s.station(ctx, cfg, workbenchlink.Request{Operation: "review-context", Revision: cfg.Revision, Inherit: cfg.Inherit})
		if e != nil || info.Meter.StationRevision == "" {
			return j, nil, "", errors.New("请使用配套工作站并核对当前工作台的连接授权和模型")
		}
		j.Model, j.Scope.Station, j.Scope.Persona = info.Model, info.Meter.StationRevision, info.Meter.PersonaVersion
		pin.Station, pin.Persona, pin.UseReading = j.Scope.Station, j.Scope.Persona, info.WorkVideoAvailable && info.ReadingAvailable
	} else if !cfg.public().Ready {
		return j, nil, "", errors.New("请先核对独立 AI 设置")
	}
	j.reading, err = s.reading(q, set, pin)
	if err != nil {
		return j, nil, "", err
	}
	j.Scope.ReadingProof, j.Reading = j.reading.proof, j.reading.text != ""
	var available []bilibili.ReviewTarget
	for _, t := range set.Items {
		if !s.includePicture(q, &t, cfg.Revision, j.Scope.Station) {
			j.Unseen++
			continue
		}
		available = append(available, t)
	}
	set.Items = available
	var ids []string
	if q.Resume {
		if old.ID == "" || old.Scope != j.Scope {
			return j, nil, "", errReviewStale
		}
		ids = old.IDs
	}
	rows, err := s.rows(q, set, ids, words)
	if err != nil {
		return j, nil, "", err
	}
	var pending []reviewRow
	for _, r := range rows {
		j.IDs = append(j.IDs, r.ID)
		if strings.TrimSpace(r.Draft) == "" {
			pending = append(pending, r)
		}
	}
	j.Total = len(pending)
	j.State, j.Phase = "running", "drafting"
	// Bind the displayed scope and count to the exact outstanding targets.
	raw, _ := json.Marshal([]any{q.Work, q.Account, q.Resume, old.ID, j, pending, set.Unknown})
	digest := sha256.Sum256(raw)
	return j, pending, hex.EncodeToString(digest[:]), nil
}

// Keep one-click exclusions separate from generated drafts and delivery
// receipts. A new scan or login revision must not reset the user's choices.
func (s *reviewer) reviewIgnores(q reviewRequest) (map[string]bool, error) {
	ids := map[string]bool{}
	err := s.record(q.name()+"-ignored.bin", &ids, nil)
	return ids, err
}

func (s *reviewer) toggleReviewIgnore(ctx context.Context, q reviewRequest) error {
	if s.app == "douyin" || q.Ignored == nil || !q.target(q.CommentID).validDraft() {
		return errReviewStale
	}
	release, err := s.lease(q)
	if err != nil {
		if hostfile.IsLockBusy(err) {
			return errReviewBusy
		}
		return errStorage
	}
	defer release()
	set, err := s.lib.Review(ctx, q.Account, q.Login, q.Work)
	if err != nil {
		return err
	}
	target, ok := set.Targets[q.CommentID]
	if !ok || target.Root != q.CommentID || target.ID != q.CommentID || !s.lib.ReviewCurrent(ctx, q.Account, q.Login, q.Work, set) {
		return errReviewStale
	}
	ids := map[string]bool{}
	return s.record(q.name()+"-ignored.bin", &ids, func() error {
		if *q.Ignored {
			ids[q.CommentID] = true
		} else {
			delete(ids, q.CommentID)
		}
		return nil
	})
}

func reviewRoots(items []bilibili.ReviewTarget, ignored map[string]bool) []bilibili.ReviewTarget {
	var roots []bilibili.ReviewTarget
	for _, item := range items {
		if item.ID == item.Root && !ignored[item.ID] {
			roots = append(roots, item)
		}
	}
	return roots
}

func (s *reviewer) handle(ctx context.Context, q reviewRequest) (reviewResult, error) {
	var out reviewResult
	if !s.allowed(q.target("1")) {
		return out, errReviewStale
	}
	old, err := s.status(q)
	if err != nil {
		return out, err
	}
	if old.ID != "" {
		out.Job = &old.reviewStatus
	}
	var ignored map[string]bool
	switch q.Action {
	case "ignore":
		return out, s.toggleReviewIgnore(ctx, q)
	case "progress":
		return out, nil
	case "cancel":
		return out, s.change(q, q.Previous, func(j *reviewJob) { j.Stopping = true; j.Notice = "正在取消，已保存的草稿会保留。" })
	case "list":
	case "preview", "start":
		if old.State == "running" {
			return out, errReviewBusy
		}
	default:
		return out, errors.New("未知的审核操作")
	}
	if s.app != "douyin" {
		ignored, err = s.reviewIgnores(q)
		if err != nil {
			return out, err
		}
		for id := range ignored {
			out.IgnoredIDs = append(out.IgnoredIDs, id)
		}
	}
	if q.Action == "list" && old.ID == "" {
		return out, nil
	}
	set, err := s.lib.Review(ctx, q.Account, q.Login, q.Work)
	if err != nil {
		return out, err
	}
	if s.app != "douyin" {
		set.Items = reviewRoots(set.Items, ignored)
	}
	if q.Action == "list" {
		cfg, readErr := s.read()
		if readErr != nil {
			return out, readErr
		}
		filter, e := s.interaction(q)
		if e != nil {
			return out, e
		}
		if len(old.IDs) > 0 {
			out.Items, err = s.rows(q, set, old.IDs, strings.Fields(filter.Keywords))
		}
		if old.State != "running" && (q.reviewSnapshot(set) != old.Scope.Snapshot || !s.sameFilter(old.Scope, filter) || old.Scope.Revision != cfg.Revision || set.Checked != old.Scope.Checked || set.NoteVersion != old.Scope.Note || q.Login != old.Scope.Login) {
			old.State = "changed"
			old.Notice = "过滤词、AI 设置、作品或登录已更新。请点「一键回复」重新核对，已有草稿会保留。"
			if s.app == "douyin" {
				old.Notice = "过滤词、评论快照、AI 设置或授权已更新。请点「一键回复」重新核对，已有草稿会保留。"
			}
		}
		return out, err
	}
	if q.Resume && old.ID != q.Previous {
		return out, errReviewStale
	}
	j, rows, proof, err := s.plan(ctx, q, old, set)
	if err != nil {
		return out, err
	}
	if q.Action == "preview" {
		return reviewResult{Job: &j.reviewStatus, Proof: proof, Unknown: set.Unknown}, nil
	}
	if proof != q.Confirm {
		return out, errReviewStale
	}
	release, err := s.lease(q)
	if err != nil {
		if hostfile.IsLockBusy(err) {
			return out, errReviewBusy
		}
		return out, errStorage
	}
	// A second window can change an exclusion between planning and acquiring
	// the job lease. Never start a stale set of model calls.
	if s.app != "douyin" {
		current, e := s.reviewIgnores(q)
		if e != nil || !maps.Equal(ignored, current) {
			release()
			if e != nil {
				return out, e
			}
			return out, errReviewStale
		}
	}
	j.ID = rand.Text()
	if j.Total == 0 {
		j.State = "completed"
	}
	if set.Unknown > 0 {
		j.Notice = fmt.Sprintf("已跳过 %d 个作者不明的楼层，请刷新评论。", set.Unknown)
	}
	if j.Filtered > 0 {
		j.Notice += fmt.Sprintf("已按关键词跳过 %d 条评论。", j.Filtered)
	}
	if j.Unseen > 0 {
		j.Notice += fmt.Sprintf("跳过 %d 条未识别或缺图的评论。请先识别图片，再点「一键回复」。", j.Unseen)
	}
	var disk reviewJob
	err = s.record(q.name()+".bin", &disk, func() error {
		if disk.ID != old.ID || disk.State == "running" {
			return errConflict
		}
		disk = j
		return nil
	})
	if err != nil || j.Total == 0 {
		release()
	} else {
		go s.work(q, j, set, rows, release)
	}
	return reviewResult{Job: &j.reviewStatus}, err
}

func (s *reviewer) check(ctx context.Context, q reviewRequest, j reviewJob, set bilibili.ReviewSet) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var now reviewJob
	if err := s.record(q.name()+".bin", &now, nil); err != nil {
		return err
	}
	if now.ID != j.ID || now.Stopping || now.State != "running" {
		return context.Canceled
	}
	cfg, err := s.read()
	if err != nil {
		return err
	}
	filter, e := s.interaction(q)
	if e != nil || !s.sameFilter(j.Scope, filter) || cfg.Revision != j.Scope.Revision || !s.lib.ReviewCurrent(ctx, q.Account, q.Login, q.Work, set) {
		return errReviewStale
	}
	return nil
}

// The caller holds the job lease. Reconcile only the exact draft version we
// reserved. A manual edit or another job cannot advance this cursor.
func (s *reviewer) finishReview(q reviewRequest, id string, cause error, interrupted bool) (reviewJob, error) {
	var j reviewJob
	err := s.withState(func(dir *os.Root) error {
		return s.recordLocked(dir, q.name()+".bin", &j, func() error {
			if j.ID != id || j.State != "running" {
				return errConflict
			}
			if j.PendingID != "" && j.PendingRevision != "" {
				var d Draft
				if err := s.recordLocked(dir, "draft-"+q.target(j.PendingID).digest()+".bin", &d, nil); err != nil {
					return err
				}
				if d.Revision == j.PendingRevision && j.Processed < j.Total {
					j.Processed++
				}
			}
			j.PendingID, j.PendingRevision = "", ""
			switch {
			case j.Stopping:
				j.State, j.Notice = "cancelled", "已停止生成，已保存的草稿保留。"
			case j.Total > 0 && j.Processed == j.Total:
				j.State = "completed"
			case interrupted || errors.Is(cause, context.Canceled):
				j.State, j.Notice = "interrupted", "上次生成已中断。请核对已保存草稿后继续。"
			case cause != nil:
				j.State, j.Notice = "failed", cause.Error()
			default:
				j.State = "completed"
			}
			j.Stopping = false
			return nil
		})
	})
	return j, err
}

// Serialize the final cancellation/config check and the draft write with
// changes from other windows. No model or network access inside the lock.
func (s *reviewer) saveReviewDraft(ctx context.Context, q reviewRequest, id string, row reviewRow, revision, text string) error {
	target := q.target(row.ID)
	if !s.allowed(target) {
		return errReviewStale
	}
	if err := s.rememberDraft(target); err != nil {
		return err
	}
	return s.withState(func(dir *os.Root) error {
		var j reviewJob
		var cfg settings
		var filter interaction
		if s.recordLocked(dir, q.name()+".bin", &j, nil) != nil || s.recordLocked(dir, "model.bin", &cfg, nil) != nil || s.recordLocked(dir, q.controls(), &filter, nil) != nil {
			return errStorage
		}
		if j.ID != id || j.State != "running" || j.Stopping {
			return context.Canceled
		}
		if j.PendingID != row.ID || revision == "" || j.PendingRevision != revision || j.Scope.Login != q.Login || cfg.Revision != j.Scope.Revision || !s.sameFilter(j.Scope, filter) {
			return errReviewStale
		}
		var d Draft
		return s.recordLocked(dir, "draft-"+target.digest()+".bin", &d, func() error {
			if d.Revision != row.Version {
				return errConflict
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			d = Draft{Revision: revision, Text: text}
			return nil
		})
	})
}

func (s *reviewer) work(q reviewRequest, j reviewJob, set bilibili.ReviewSet, rows []reviewRow, release func()) {
	defer release()
	ctx, cancel := context.WithCancelCause(s.lifetime)
	defer cancel(nil)
	// Observe cancel and scope changes from any window, including while a
	// provider is streaming. Do not tie the worker to a single HTTP request.
	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := s.check(ctx, q, j, set); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	run := func() error {
		for _, row := range rows {
			if err := s.check(ctx, q, j, set); err != nil {
				return err
			}
			target := q.target(row.ID)
			d, err := s.draft(target, nil)
			if err != nil {
				return err
			}
			if d.Revision != row.Version {
				return errConflict
			}
			revision := rand.Text()
			if err = s.change(q, j.ID, func(now *reviewJob) {
				if !now.Stopping {
					now.PendingID, now.PendingRevision = row.ID, revision
				} else {
					revision = ""
				}
			}); err != nil {
				return err
			}
			if revision == "" {
				return context.Canceled
			}
			call, stop := context.WithTimeout(ctx, 5*time.Minute)
			pin := interaction{Config: j.Scope.Revision, Station: j.Scope.Station, Persona: j.Scope.Persona, UseReading: j.Reading}
			answer, err := s.replyDraft(call, q, set, row.ReviewTarget, pin, j.reading)
			stop()
			if err != nil {
				return err
			}
			if err := s.check(ctx, q, j, set); err != nil {
				return err
			}
			if err = s.saveReviewDraft(ctx, q, j.ID, row, revision, answer.Text); err != nil {
				return err
			}
			if err = s.change(q, j.ID, func(now *reviewJob) { now.Processed++; now.PendingID, now.PendingRevision = "", "" }); err != nil {
				return err
			}
		}
		return nil
	}
	err := run()
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	// A failed final write is also recoverable: the lease is released and
	// status() reports interruption, retaining the individual saved drafts.
	_, _ = s.finishReview(q, j.ID, err, false)
}
