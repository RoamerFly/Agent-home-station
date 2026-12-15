package station

import (
	"context"
	"errors"
	"sync"
	"time"

	"wechat-bot/internal/workbench/biliplatform"
)

type biliReviewStatus struct {
	State     string     `json:"state"`
	Phase     string     `json:"phase"`
	Total     int        `json:"total"`
	Processed int        `json:"processed"`
	Notice    string     `json:"notice,omitempty"`
	RetryAt   *time.Time `json:"retry_at,omitempty"`
	finished  time.Time
}

type biliReviewJobKey struct {
	scope, work string
}

type biliReviewJobs struct {
	mu     sync.Mutex
	byWork map[biliReviewJobKey]*biliReviewStatus
}

func (j *biliReviewJobs) view(scope, work string) *biliReviewStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	if stored := j.byWork[biliReviewJobKey{scope, work}]; stored != nil {
		copy := *stored
		return &copy
	}
	return nil
}

func (c *creatorAutomation) startBiliReplyReview(a creatorPlatformAccount, work string, replace bool) (biliReviewStatus, error) {
	j := &c.biliReviewJobs
	j.mu.Lock()
	defer j.mu.Unlock()
	if c.chat.ctx.Err() != nil {
		return biliReviewStatus{}, errors.New("工作站正在关闭，请重启后继续")
	}
	now := time.Now()
	for key, status := range j.byWork {
		if key.scope == a.Scope && status.State == "running" {
			if key.work == work {
				return *status, nil
			}
			return biliReviewStatus{}, errors.New("另一件作品正在生成回复，请等待该任务结束")
		}
		if !status.finished.IsZero() && now.Sub(status.finished) > time.Hour {
			delete(j.byWork, key)
		}
	}
	if j.byWork == nil {
		j.byWork = make(map[biliReviewJobKey]*biliReviewStatus)
	}
	status := &biliReviewStatus{State: "running", Phase: "checking"}
	j.byWork[biliReviewJobKey{a.Scope, work}] = status
	go c.runBiliReplyReview(a, work, replace, status)
	return *status, nil
}

func (c *creatorAutomation) runBiliReplyReview(a creatorPlatformAccount, work string, replace bool, status *biliReviewStatus) {
	ctx, cancel := context.WithTimeout(c.chat.ctx, 30*time.Minute)
	defer cancel()
	update := func(phase string, total, processed int) {
		c.biliReviewJobs.mu.Lock()
		defer c.biliReviewJobs.mu.Unlock()
		status.Phase, status.Total, status.Processed = phase, total, processed
	}
	err := func() error {
		verify, cancelVerify := context.WithTimeout(ctx, 30*time.Second)
		verified, err := c.account(verify, "bilibili")
		verifyErr := verify.Err()
		cancelVerify()
		if verifyErr != nil {
			return verifyErr
		}
		if err != nil {
			return err
		}
		if verified.Scope != a.Scope || verified.Cookie != a.Cookie {
			return errors.New("B 站账号已变化，请刷新作品后继续")
		}
		db, err := openCreatorLedger(ctx, c.chat.home.dataDir)
		if err != nil {
			return errors.New("创作者回合账本暂不可用")
		}
		defer db.Close()
		update("waiting", 0, 0)
		return c.buildBiliReplyReview(ctx, db, verified, work, replace, update)
	}()
	c.biliReviewJobs.mu.Lock()
	defer c.biliReviewJobs.mu.Unlock()
	status.finished = time.Now()
	status.State = "completed"
	if err == nil {
		return
	}
	status.State = "failed"
	var pause biliBackoff
	switch {
	case errors.As(err, &pause):
		status.Notice, status.RetryAt = pause.Error(), &pause.Until
	case errors.Is(err, biliplatform.ErrIncompleteList) && status.Phase == "scanning":
		status.Notice = "主评论或楼中楼未能完整核对，已保留原评论和草稿。本次尚未生成新草稿，请稍后重试。"
	case biliCommentsClosed(err):
		status.Notice = "B 站已关闭该作品的评论区"
	case errors.Is(err, context.DeadlineExceeded):
		status.Notice = map[string]string{
			"checking":      "核对 B 站登录状态超时",
			"waiting":       "等待评论读取队列超时",
			"scanning":      "读取作品评论超时，请稍后重试",
			"understanding": "读取作品上下文超时，请稍后重试",
			"drafting":      "模型生成草稿超时，已保存此前生成的草稿",
		}[status.Phase]
	case errors.Is(err, context.Canceled):
		status.Notice = "生成已中断，已保存此前生成的草稿"
	case errors.Is(err, errCreatorDraftIncomplete), errors.Is(err, errCreatorCommentImages):
		status.State, status.Notice = "partial", "部分评论未生成新草稿，可以继续补写、单条重试或手动填写。"
	default:
		status.Notice = err.Error()
	}
}

func fillBiliReplyDrafts(ctx context.Context, needs []creatorReplyTarget, batchSize int,
	generate func(context.Context, []creatorReplyTarget) ([]creatorReplyDraft, error),
	save func([]creatorReplyDraft) error, progress func(int)) error {
	var incomplete error
	for offset := 0; offset < len(needs); {
		end := min(offset+batchSize, len(needs))
		batch := needs[offset:end]
		batchCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		drafts, err := generate(batchCtx, batch)
		cancel()
		if len(drafts) > 0 {
			if saveErr := save(drafts); saveErr != nil {
				return saveErr
			}
		}
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil && len(batch) > 1 {
			// Only retry unresolved targets. Keep the reduced batch size for later work.
			done := make(map[string]bool, len(drafts))
			for _, draft := range drafts {
				done[draft.ID] = true
			}
			pending := make([]creatorReplyTarget, 0, len(needs)-len(done))
			pending = append(pending, needs[:offset]...)
			for _, target := range batch {
				if done[target.ID] {
					pending = append(pending, target)
				}
			}
			offset = len(pending)
			progress(offset)
			for _, target := range batch {
				if !done[target.ID] {
					pending = append(pending, target)
				}
			}
			needs = append(pending, needs[end:]...)
			batchSize = max(1, len(batch)/2)
			continue
		}
		if errors.Is(err, errCreatorDraftIncomplete) || errors.Is(err, errCreatorCommentImages) {
			if incomplete == nil {
				incomplete = err
			} else if !errors.Is(incomplete, errCreatorCommentImages) && errors.Is(err, errCreatorCommentImages) {
				incomplete = errors.Join(incomplete, err)
			}
		} else if err != nil {
			progress(offset + len(drafts))
			return err
		}
		offset = end
		progress(offset)
	}
	return incomplete
}
