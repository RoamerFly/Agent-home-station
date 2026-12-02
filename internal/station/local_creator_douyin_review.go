package station

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/websession"
)

func (c *creatorAutomation) handleDouyinReview(w http.ResponseWriter, ctx context.Context, db *sql.DB, a creatorPlatformAccount,
	revision uint64, work, action string, drafts []creatorReplyDraft, replace bool) {
	if revision != a.Douyin.Revision || !validCreatorWorkID("douyin", work) || !a.Douyin.RepliesEnabled || c.douyinCheck(ctx, a) != nil {
		websession.Fail(w, 409, "请核对当前抖音账号、作品和评论回复授权")
		return
	}
	if action == "review-confirm" {
		seen := make(map[string]bool, len(drafts))
		if len(drafts) == 0 {
			websession.Fail(w, 400, "请选择要发送的草稿")
			return
		}
		for i, draft := range drafts {
			draft.Text = strings.TrimSpace(draft.Text)
			if !validLocalDouyinCommentID(draft.ID) || seen[draft.ID] || draft.Text == "" ||
				utf8.RuneCountInString(draft.Text) > 1000 || strings.ContainsRune(draft.Text, 0) {
				websession.Fail(w, 400, "草稿编号或正文无效")
				return
			}
			seen[draft.ID], drafts[i] = true, draft
		}
		now := time.Now()
		count, err := queueCreatorApprovedReplies(ctx, db, a.Scope, work, drafts, now, true)
		if err != nil {
			websession.Fail(w, 503, "回复未排入执行回合，请刷新后重试")
			return
		}
		out := map[string]any{"queued": count, "skipped": int64(len(drafts)) - count}
		if count > 0 {
			out["round_id"], out["round_start"] = creatorApprovedRoundID(a.Scope, work, now), now.Unix()
			time.AfterFunc(16*time.Second, func() { c.requestWake(a.App) })
		}
		websession.Respond(w, 200, out)
		return
	}

	gate := c.lane(a.App).operationGate()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		websession.Fail(w, 504, "等待评论同步超时，请刷新重试")
		return
	}
	notices, err := c.buildDouyinReplyReview(ctx, db, a, work, replace)
	if err != nil {
		websession.Fail(w, 409, err.Error())
		return
	}
	if len(notices) > 0 {
		c.respondCreatorReview(w, ctx, db, a, work, strings.Join(notices, " "))
		return
	}
	c.respondCreatorReview(w, ctx, db, a, work)
}

func (c *creatorAutomation) buildDouyinReplyReview(ctx context.Context, db *sql.DB, a creatorPlatformAccount, work string, replace bool) ([]string, error) {
	m := c.chat.home.douyinWeb
	owner, contextWork, check, err := m.creatorWorkEvidence(ctx, a.Fish, a.Owner, work)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(contextWork.Recognition) == "" {
		return nil, errors.New("请先在作品详情识别视频内容，再生成 AI 草稿")
	}
	scan, err := c.collectDouyin(ctx, db, a, work, true)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT e.id FROM event e JOIN round r ON r.id=e.round
 WHERE e.scope=? AND e.work=? AND e.can_reply AND e.operation='' AND (
 e.reply_state IN ('off','failed','review','cancelled') OR (e.reply_state='queued' AND NOT r.manual))
 ORDER BY e.time,e.id`, a.Scope, work)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}

	guard := func(ctx context.Context) error { return c.douyinCheck(ctx, a) }
	scope := localDouyinExecutionScope(a.Fish, a.Owner, a.Douyin)
	set := c.creatorDouyinToolSet(a, guard)
	notice := localDouyinNoticeProof{record: a.Douyin, profile: a.Profile}
	var needs []creatorReplyTarget
	var missing bool
	for _, id := range ids {
		evidence, found, err := m.readExecutionNotice(ctx, scope, id)
		if err != nil {
			return nil, err
		}
		input, candidates, source, valid := creatorNoticeRelationInput(evidence)
		if !found || !valid || evidence.creatorAccount != owner.ID || evidence.round.WorkID != work {
			missing = true
			continue
		}
		relation, allowed, err := creatorDouyinRelation(ctx, set, m, a, scope, input, notice, evidence, candidates, source)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			missing = true
			continue
		}
		if !allowed {
			if _, err := db.ExecContext(ctx, "UPDATE event SET reply_state='skipped',draft='' WHERE scope=? AND work=? AND id=? AND reply_state='review' AND operation=''", a.Scope, work, id); err != nil {
				return nil, err
			}
			continue
		}
		selected, err := reserveDouyinReview(ctx, db, a.Scope, work, id, relation, replace)
		if err != nil {
			return nil, err
		}
		if selected {
			needs = append(needs, douyinCreatorReplyTarget(id, owner.ID, relation))
		}
	}
	var notices []string
	if missing || scan.HasMore || scan.Progress != "" {
		notices = append(notices, "部分抖音通知或评论楼层尚未核实，待核实后可重新生成。")
	}
	if len(needs) == 0 {
		return notices, nil
	}
	interpret, cancel := context.WithTimeout(ctx, 35*time.Second)
	contextWork, _ = c.chat.loadCreatorUnderstanding(interpret, owner, contextWork, true, check)
	cancel()
	batchSize := 12
	if settings, err := c.chat.models.View(); err == nil {
		batchSize = max(1, min(16, settings.MaxTokens/64))
	}
	partial := false
	for offset := 0; offset < len(needs); offset += batchSize {
		if err := check(); err != nil {
			return nil, err
		}
		drafts, generationErr := generateCreatorReplies(ctx, c.chat, owner, contextWork, needs[offset:min(offset+batchSize, len(needs))], true)
		if err := guard(ctx); err != nil {
			return nil, err
		}
		for _, draft := range drafts {
			if _, err := db.ExecContext(ctx, "UPDATE event SET draft=? WHERE scope=? AND work=? AND id=? AND reply_state='review'",
				draft.Text, a.Scope, work, draft.ID); err != nil {
				return nil, err
			}
		}
		if generationErr != nil {
			if !errors.Is(generationErr, errCreatorDraftIncomplete) {
				return nil, generationErr
			}
			partial = true
		}
	}
	if partial {
		notices = append(notices, "部分草稿尚未生成，可点单条 AI 回复或手动填写。")
	}
	return notices, nil
}

func reserveDouyinReview(ctx context.Context, db *sql.DB, scope, work, id string, relation localDouyinRoundRelationResult, replace bool) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	author := relation.targetRow.AuthorName
	if strings.TrimSpace(author) == "" {
		author = "抖音评论者"
	}
	result, err := tx.ExecContext(ctx, `UPDATE event SET text=?,author=?,root=?,reply_state='review',draft=CASE WHEN reply_state='review' AND NOT ? THEN draft ELSE '' END
 WHERE scope=? AND work=? AND id=? AND can_reply AND operation='' AND (
 reply_state IN ('off','failed','review','cancelled') OR (reply_state='queued' AND EXISTS(SELECT 1 FROM round WHERE id=event.round AND NOT manual)))`,
		relation.Text, author, relation.CID, replace, scope, work, id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return false, err
	}
	root := relation.ReplyID
	if root == "" || root == "0" {
		root = relation.CID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO douyin_review_target(scope,work,id,thread_root) VALUES(?,?,?,?)
 ON CONFLICT(scope,work,id) DO UPDATE SET thread_root=excluded.thread_root`, scope, work, id, root); err != nil {
		return false, err
	}
	var draft string
	if err = tx.QueryRowContext(ctx, "SELECT draft FROM event WHERE scope=? AND work=? AND id=?", scope, work, id).Scan(&draft); err != nil {
		return false, err
	}
	return draft == "", tx.Commit()
}
