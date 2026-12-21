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
	"wechat-bot/internal/workbench/bilicoord"
	"wechat-bot/internal/workbench/reviewdata"
)

type deliveryLibrary interface {
	CurrentLogin(mid, login string) bool
	Submit(context.Context, bilibili.Submission, func() error) bilibili.Outcome
}

type selection struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}
type deliveryRequest struct {
	Batch     bool   `json:"batch"`
	Operation string `json:"operation"`
	Comment   string `json:"comment"`
	reviewRequest
	Drafts []selection `json:"drafts"`
}
type deliveryItem struct {
	Checks []interactionCheck `json:"checks,omitempty"`
	Like   string             `json:"like,omitempty"`
	reviewRow
	bilibili.Outcome
}
type deliveryRound struct {
	AreaID    string         `json:"area_id,omitempty"`
	AreaType  string         `json:"area_type,omitempty"`
	Direct    bool           `json:"direct,omitempty"`
	Danmaku   bool           `json:"danmaku,omitempty"`
	DMBatch   string         `json:"dm_batch,omitempty"`
	Automatic bool           `json:"automatic,omitempty"`
	Batch     bool           `json:"batch,omitempty"`
	Operation string         `json:"operation,omitempty"`
	Checked   int64          `json:"checked,omitempty"`
	ID        string         `json:"id"`
	Work      string         `json:"work"`
	Started   time.Time      `json:"started"`
	State     string         `json:"state"`
	Reason    string         `json:"reason,omitempty"`
	Stopping  bool           `json:"stopping,omitempty"`
	Items     []deliveryItem `json:"items"`
}
type deliveryBook struct {
	shared bilicoord.History
	Rounds []deliveryRound `json:"rounds"`
	Next   time.Time       `json:"next"`
}
type deliveryResult struct {
	Root    string                      `json:"root,omitempty"`
	Details []reviewdata.PendingReceipt `json:"details,omitempty"`
	Targets int                         `json:"targets"`
	Pending int                         `json:"pending"`
	Proof   string                      `json:"proof,omitempty"`
	Round   *deliveryRound              `json:"round,omitempty"`
	Rounds  []deliveryRound             `json:"rounds,omitempty"`
}

var errDispatch = errors.New("已有发送任务，请在「执行回合」查看")
var errApproval = errors.New("确认内容、账号或评论已变化，请重新核对后发送")

func (q reviewRequest) journal() string {
	q.Work = ""
	return "deliveries-" + q.target("").digest() + ".bin"
}
func (b deliveryBook) latest() string {
	if len(b.Rounds) == 0 {
		return ""
	}
	return b.Rounds[0].ID
}
func (b deliveryBook) blocked(work string) map[string]bool {
	ids := map[string]bool{}
	for id, v := range b.shared.Works[work] {
		if v.Reply != "" {
			ids[id] = true
		}
	}
	for _, r := range b.Rounds {
		if r.Work == work && r.Operation == "" {
			for _, item := range r.Items {
				switch item.State {
				case "accepted", "uncertain", "queued":
					ids[item.ID] = true
				}
			}
		}
	}
	return ids
}
func (s *reviewer) dispatchLock() (func(), error) {
	release, err := hostfile.TryLock(filepath.Join(s.dir, "dispatch.lock"))
	if hostfile.IsLockBusy(err) {
		return nil, errDispatch
	}
	if err != nil {
		return nil, errStorage
	}
	return release, nil
}
func (s *reviewer) updateRound(q reviewRequest, id string, fn func(*deliveryRound, *deliveryBook) error) error {
	var b deliveryBook
	return s.record(q.journal(), &b, func() error {
		if id == "" || b.latest() != id || b.Rounds[0].State != "running" {
			return errConflict
		}
		return fn(&b.Rounds[0], &b)
	})
}
func (r *deliveryRound) finish(state, reason string) {
	r.State, r.Reason = state, reason
	for i, it := range r.Items {
		switch it.status() {
		case "queued":
			r.Items[i].result(bilibili.Outcome{State: "cancelled", Reason: "未提交"})
		case "uncertain":
			r.State, r.Reason = "uncertain", it.Reason
		}
	}
}
func (s *reviewer) localBook(q reviewRequest) (deliveryBook, error) {
	var b deliveryBook
	err := s.record(q.journal(), &b, nil)
	if err != nil || len(b.Rounds) == 0 || b.Rounds[0].State != "running" {
		return b, err
	}
	release, err := s.dispatchLock()
	if errors.Is(err, errDispatch) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	defer release()
	err = s.updateRound(q, b.latest(), func(r *deliveryRound, _ *deliveryBook) error {
		r.finish("interrupted", "上次执行中断，未提交的项目已停止。")
		return nil
	})
	if err != nil && !errors.Is(err, errConflict) {
		return b, err
	}
	var fresh deliveryBook
	err = s.record(q.journal(), &fresh, nil)
	return fresh, err
}

func (s *reviewer) registerDelivery(mux *http.ServeMux, lib deliveryLibrary) {
	if reader, ok := lib.(interactionReader); ok {
		s.registerInteractionChecks(mux, reader)
	}
	mux.HandleFunc("POST /api/delivery", func(w http.ResponseWriter, r *http.Request) {
		var q deliveryRequest
		if !readRequest(r, &q) || !commentID.MatchString(q.Account) || q.Login == "" || !lib.CurrentLogin(q.Account, q.Login) {
			respond(w, nil, errApproval)
			return
		}
		out, err := s.delivery(r.Context(), lib, q)
		if !lib.CurrentLogin(q.Account, q.Login) {
			err = errApproval
		}
		respond(w, out, err)
	})
}

func (s *reviewer) delivery(ctx context.Context, lib deliveryLibrary, in deliveryRequest) (deliveryResult, error) {
	var out deliveryResult
	q := in.reviewRequest
	b, err := s.book(q)
	if err != nil {
		return out, err
	}
	switch q.Action {
	case "summary", "locate":
		for work, items := range b.shared.Works {
			for id, v := range items {
				out.Targets++
				p := reviewdata.PendingReceipt{Work: work, ID: id, Like: v.Like == "uncertain", Reply: v.Reply == "uncertain", Delete: v.Delete == "uncertain"}
				if !p.Unresolved() {
					continue
				}
				if q.Action == "summary" {
					out.Details = append(out.Details, p)
					continue
				}
				if work != q.Work || id != in.Comment {
					continue
				}
				source, ok := lib.(interface {
					CommentRoot(context.Context, string, string, string, string) (string, error)
				})
				if !ok || !commentID.MatchString(id) {
					return out, errApproval
				}
				out.Root, err = source.CommentRoot(ctx, q.Account, q.Login, work, id)
				return out, err
			}
		}
		if q.Action == "locate" {
			return out, errors.New("记录已变化，请重新核对本机互动记录")
		}
		out.Pending = len(out.Details)
		return out, nil
	case "list":
		return deliveryResult{Rounds: b.Rounds}, nil
	case "cancel":
		return out, s.updateRound(q, q.Previous, func(r *deliveryRound, _ *deliveryBook) error {
			r.Stopping = true
			r.Reason = "正在停止，已提交的请求无法撤回。"
			return nil
		})
	case "preview", "confirm":
		if q.target("1").dynamicDraft() {
			if in.Batch || !commentID.MatchString(in.Comment) {
				return out, errApproval
			}
		} else if !q.target("1").valid() {
			return out, errApproval
		}
		if in.Operation == "" && len(in.Drafts) == 0 {
			return out, errApproval
		}
		// Only the inline editor names one explicit reply target. A batch
		// containing one row must still use the automatic eligibility rules.
		if in.Operation == "" && in.Comment != "" && (in.Batch || len(in.Drafts) != 1 || in.Drafts[0].ID != in.Comment) {
			return out, errApproval
		}
		if len(b.Rounds) > 0 && b.Rounds[0].State == "running" {
			return out, errDispatch
		}
	default:
		return out, errors.New("未知的发送操作")
	}
	set, err := s.lib.Review(ctx, q.Account, q.Login, q.Work)
	if err != nil {
		return out, err
	}
	cfg, err := s.read()
	if err != nil {
		return out, err
	}
	r := deliveryRound{Work: q.Work, Direct: in.Operation == "" && in.Comment != "", Batch: in.Operation != "" && in.Comment == "" || in.Operation == "" && (in.Batch || len(in.Drafts) > 1), Operation: in.Operation, State: "running", Checked: set.Checked}
	if q.target("1").dynamicDraft() {
		if r.Batch || !commentID.MatchString(set.AID) || !commentID.MatchString(set.AreaType) {
			return out, errApproval
		}
		r.AreaID, r.AreaType = set.AID, set.AreaType
	}
	var guard func() error
	if r.Batch {
		v, e := s.interaction(q)
		if e != nil {
			return out, e
		}
		words := strings.Fields(v.Keywords)
		var candidates []bilibili.ReactionTarget
		for _, t := range set.Reactions {
			if !t.Missing && t.Pictures == 0 && !skipText(words, t.Text) {
				candidates = append(candidates, t)
			}
		}
		set.Reactions = candidates
		selected := make(map[string]bool, len(in.Drafts))
		for _, sel := range in.Drafts {
			selected[sel.ID] = true
		}
		for _, t := range set.Items {
			if selected[t.ID] && skipText(words, t.Text) {
				return out, errors.New("过滤关键词已变化，请重新核对批量回复")
			}
		}
		guard = func() error {
			current, e := s.interaction(q)
			if e != nil || current.Keywords != v.Keywords {
				return errApproval
			}
			return nil
		}
	}
	if in.Operation != "" {
		r.Items, err = b.planReactions(in, set)
		if err != nil {
			return out, err
		}
	} else {
		rows := map[string]bilibili.ReviewTarget{}
		if r.Direct {
			t, ok := set.Targets[in.Comment]
			if !ok || t.ID != in.Comment || t.Text == "" && t.Pictures <= t.RootPictures {
				return out, errors.New("无法核对选中的评论，请刷新楼层后再试")
			}
			rows[t.ID] = t
		} else {
			ignored, err := s.reviewIgnores(q)
			if err != nil {
				return out, err
			}
			for _, t := range reviewRoots(set.Items, ignored) {
				rows[t.ID] = t
			}
		}
		skip := b.blocked(q.Work)

		for _, sel := range in.Drafts {
			t, ok := rows[sel.ID]
			if skip[sel.ID] {
				return out, errors.New("该评论已在队列、已有回执或结果待核对，请查看「执行回合」")
			}
			if !ok {
				return out, errors.New("一键回复仅处理未回复且未忽略的主评论，请刷新评论核对")
			}
			if t.Missing {
				return out, errPictureMissing
			}
			if t.Identity == "" || !q.target(t.ID).validDraft() {
				return out, errApproval
			}
			delete(rows, sel.ID)
			d, err := s.draft(q.target(sel.ID), nil)
			if err != nil {
				return out, err
			}
			if d.Revision != sel.Version || strings.TrimSpace(d.Text) == "" || len(d.Text) > 12000 {
				return out, errApproval
			}
			r.Items = append(r.Items, deliveryItem{reviewRow: reviewRow{t, d.Text, d.Revision}, Outcome: bilibili.Outcome{State: "queued"}})
		}
	}
	raw, _ := json.Marshal([]any{q.Account, q.Login, in.Comment, set.AID, set.Checked, set.CatalogAt, set.NoteAt, set.DetailAt, cfg.Revision, b.shared.Revision, b.latest(), r})
	proof := fmt.Sprintf("%x", sha256.Sum256(raw))
	if q.Action == "preview" {
		return deliveryResult{Proof: proof, Round: &r}, nil
	}
	if in.Confirm != proof || ctx.Err() != nil {
		return out, errApproval
	}
	return s.startDelivery(s.lifetime, lib, q, r, b, set, cfg.Revision, guard)
}

func (s *reviewer) startDelivery(ctx context.Context, lib deliveryLibrary, q reviewRequest, r deliveryRound, b deliveryBook, set bilibili.ReviewSet, revision string, guard func() error) (deliveryResult, error) {
	var out deliveryResult
	release, err := s.dispatchLock()
	if err != nil {
		return out, err
	}
	unlock, err := s.lease(q)
	if err != nil {
		release()
		return out, errReviewBusy
	}
	account, err := bilicoord.Acquire(s.base, q.Account)
	if err != nil {
		unlock()
		release()
		return out, err
	}
	done := func() { account.Close(); unlock(); release() }
	if account.Revision != b.shared.Revision {
		done()
		return out, errApproval
	}
	r.Started, r.ID = time.Now(), rand.Text()
	var disk deliveryBook
	err = s.record(q.journal(), &disk, func() error {
		if disk.latest() != b.latest() {
			return errConflict
		}
		disk.Rounds = append([]deliveryRound{r}, disk.Rounds...)
		return nil
	})
	if err != nil {
		done()
		return out, err
	}
	if r.Automatic || r.Danmaku {
		s.dispatch(ctx, lib, q, r, set, revision, account, done, guard)
		current, e := s.localBook(q)
		if e != nil {
			return out, e
		}
		if current.latest() != r.ID || current.Rounds[0].State != "completed" {
			if r.Danmaku {
				if current.latest() == r.ID && current.Rounds[0].Reason != "" {
					return out, errors.New(current.Rounds[0].Reason)
				}
				return out, errors.New("弹幕点赞未完成，请查看执行回合")
			}
			return out, errors.New("自动互动未完成，请查看执行回合")
		}
	} else {
		go s.dispatch(ctx, lib, q, r, set, revision, account, done, guard)
	}
	return deliveryResult{Round: &r}, nil
}

// Save an ambiguous outcome BEFORE crossing the network boundary. A crash
// after this point must never turn the same comment back into a retry.
func (s *reviewer) dispatch(ctx context.Context, lib deliveryLibrary, q reviewRequest, r deliveryRound, set bilibili.ReviewSet, revision string, account *bilicoord.Lease, done func(), guard func() error) {
	defer done()
	finish := func(state, reason string) {
		_ = s.updateRound(q, r.ID, func(current *deliveryRound, _ *deliveryBook) error {
			current.finish(state, reason)
			return nil
		})
	}
	for i, it := range r.Items {
		for {
			var b deliveryBook
			if s.record(q.journal(), &b, nil) != nil || b.latest() != r.ID {
				return
			}
			if b.Rounds[0].Stopping || ctx.Err() != nil {
				finish("cancelled", "已停止发送")
				return
			}
			delay := time.Until(b.Next)
			if delay <= 0 {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(min(delay, 500*time.Millisecond)):
			}
		}
		check := func() error {
			if guard != nil {
				if err := guard(); err != nil {
					return err
				}
			}
			cfg, err := s.read()
			if err != nil || cfg.Revision != revision || !r.Danmaku && !s.lib.ReviewCurrent(ctx, q.Account, q.Login, q.Work, set) {
				return errApproval
			}
			if r.Danmaku && (!lib.CurrentLogin(q.Account, q.Login) || guard == nil || r.Operation != bilibili.Like) {
				return errApproval
			}
			if r.Operation != "" {
				return nil
			}
			d, err := s.draft(q.target(it.ID), nil)
			expected := it.Draft
			if r.Automatic {
				expected = ""
			}
			if err != nil || d.Revision != it.Version || d.Text != expected {
				return errApproval
			}
			return nil
		}
		if err := check(); err != nil {
			finish("failed", err.Error())
			return
		}
		input := bilibili.Submission{AreaType: r.AreaType, Manual: r.Direct || r.AreaType != "", Operation: r.Operation, MID: q.Account, Login: q.Login, Work: q.Work, AID: set.AID, ID: it.ID, Root: it.Root, Identity: it.Identity, Text: it.Draft}
		var claim *bilicoord.Reservation
		result := lib.Submit(ctx, input, func() error {
			if err := check(); err != nil {
				return err
			}
			err := s.updateRound(q, r.ID, func(cur *deliveryRound, b *deliveryBook) error {
				if ctx.Err() != nil || cur.Stopping || cur.Items[i].status() != "queued" {
					return errApproval
				}
				cur.Items[i].result(bilibili.Outcome{State: "uncertain", Reason: "尚无明确回执，请先到 B 站核对，不会自动重发。"})
				b.Next = time.Now().Add(6 * time.Second)
				return nil
			})
			if err != nil {
				return err
			}
			kind := r.Operation
			if kind == "" {
				kind = "reply"
			}
			claim, err = account.Reserve(q.Work, it.ID, kind, r.Batch, set.Checked)
			return err
		})
		persistFailed := claim != nil && claim.Finish(result.State) != nil
		stop := false
		if s.updateRound(q, r.ID, func(cur *deliveryRound, _ *deliveryBook) error {
			cur.Items[i].result(result)
			switch {
			case persistFailed:
				cur.finish("failed", "未能同步本机回执，请先核对平台结果。")
			case cur.Stopping:
				cur.finish("cancelled", "已停止发送")
			case result.State == "uncertain" || result.State == "not_submitted":
				cur.finish("failed", result.Reason)
			case i == len(r.Items)-1:
				cur.finish("completed", "")
			}
			stop = cur.State != "running"
			return nil
		}) != nil || stop {
			return
		}
	}
}
