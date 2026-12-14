package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/creatorledger"
)

func (c *creatorAutomation) respondCreatorReview(w http.ResponseWriter, ctx context.Context, db *sql.DB, a creatorPlatformAccount, work string, pending ...string) {
	if !validCreatorWorkID(a.App, work) {
		websession.Fail(w, 400, "请选择要审核回复的作品")
		return
	}
	var job *biliReviewStatus
	if a.App == "bilibili" {
		job = c.biliReviewJobs.view(a.Scope, work)
	}
	query := `SELECT e.id,e.root,e.text,e.author,e.draft,COALESCE(m.images,'') FROM event e
 LEFT JOIN bili_comment_media m ON m.scope=e.scope AND m.work=e.work AND m.id=e.id
 WHERE e.scope=? AND e.work=? AND e.reply_state='review' ORDER BY e.time,e.id`
	if a.App == "douyin" {
		query = `SELECT e.root,t.thread_root,e.text,e.author,e.draft,'' FROM event e
 JOIN douyin_review_target t ON t.scope=e.scope AND t.work=e.work AND t.id=e.id
 WHERE e.scope=? AND e.work=? AND e.reply_state='review' ORDER BY e.time,e.id`
	}
	rows, err := db.QueryContext(ctx, query, a.Scope, work)
	if err != nil {
		websession.Fail(w, 503, "待审评论暂不可读")
		return
	}
	defer rows.Close()
	items := []creatorComment{}
	missing := 0
	for rows.Next() {
		row := creatorComment{Work: work, Reply: "review"}
		var images string
		if err = rows.Scan(&row.ID, &row.Root, &row.Text, &row.Author, &row.Draft, &images); err != nil {
			break
		}
		if images != "" && json.Unmarshal([]byte(images), &row.Images) == nil {
			row.ImagePaths = biliLocalCommentImageURLs(row.Images)
		}
		if row.Draft == "" {
			missing++
		}
		items = append(items, row)
	}
	if err != nil || rows.Err() != nil {
		websession.Fail(w, 503, "待审评论暂不可读")
		return
	}
	out := map[string]any{"items": items, "missing": missing}
	if a.App == "bilibili" {
		out["job"] = job
	}
	if len(pending) != 0 {
		out["notice"] = pending[0]
	}
	websession.Respond(w, 200, out)
}

func (c *creatorAutomation) handleBiliReview(w http.ResponseWriter, ctx context.Context, db *sql.DB, a creatorPlatformAccount,
	account, work, action string, drafts []creatorReplyDraft, replace bool) {
	if !validCreatorWorkID("bilibili", work) || account != a.ID {
		websession.Fail(w, 409, "请选择当前 B 站账号的作品")
		return
	}
	if action == "review-confirm" {
		seen := map[string]bool{}
		if len(drafts) == 0 {
			websession.Fail(w, 400, "请选择要发送的草稿")
			return
		}
		for i, draft := range drafts {
			draft.Text = strings.TrimSpace(draft.Text)
			if !biliInteger.MatchString(draft.ID) || seen[draft.ID] || draft.Text == "" || len(draft.Text) > 12000 {
				websession.Fail(w, 400, "草稿编号或正文无效")
				return
			}
			seen[draft.ID] = true
			drafts[i] = draft
		}
	}
	b := c.chat.home.biliWorkbench
	if action == "review-confirm" {
		if status := c.biliReviewJobs.view(a.Scope, work); status != nil && status.State == "running" {
			websession.Fail(w, 409, "请等待此作品的草稿生成结束，再确认发送")
			return
		}
		if a.Cookie == "" || a.Cookie != b.cookie() || b.powerCheck() != nil {
			websession.Fail(w, 409, "B 站账号或应用状态已变化")
			return
		}
		now := time.Now()
		count, err := queueBiliApprovedReplies(ctx, db, a.Scope, work, drafts, now)
		if err != nil {
			websession.Fail(w, 503, "回复未排入执行回合，请刷新后重试")
			return
		}
		out := map[string]any{"queued": count, "skipped": int64(len(drafts)) - count}
		if count > 0 {
			out["round_id"] = creatorApprovedRoundID(a.Scope, work, now)
			out["round_start"] = now.Unix()
			time.AfterFunc(16*time.Second, func() { c.requestWake(a.App) })
		}
		websession.Respond(w, 200, out)
		return
	}
	if !b.interestAccountCurrent(c.chat.home, a) {
		websession.Fail(w, 409, "B 站账号或应用状态已变化")
		return
	}
	status, err := c.startBiliReplyReview(a, work, replace)
	if err != nil {
		websession.Fail(w, 409, err.Error())
		return
	}
	websession.Respond(w, http.StatusAccepted, map[string]any{"job": status})
}

func (c *creatorAutomation) buildBiliReplyReview(ctx context.Context, db *sql.DB, a creatorPlatformAccount, workID string,
	replace bool, progress func(phase string, total, processed int)) error {
	b := c.chat.home.biliWorkbench
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !b.interestAccountCurrent(c.chat.home, a) {
			return errors.New("B 站账号或应用状态已变化")
		}
		return nil
	}
	targets, err := func() (map[string]creatorReplyTarget, error) {
		gate := c.lane(a.App).operationGate()
		wait, stopWaiting := context.WithTimeout(ctx, 90*time.Second)
		defer stopWaiting()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-wait.Done():
			return nil, wait.Err()
		}
		stopWaiting()
		if err := check(); err != nil {
			return nil, err
		}
		progress("scanning", 0, 0)
		scan, cancel := context.WithTimeout(ctx, 8*time.Minute)
		defer cancel()
		targets := map[string]creatorReplyTarget{}
		snapshot := biliBrowseComments{}
		observed := time.Now().UnixMilli()
		events, err := b.collectCreatorWork(scan, a.Cookie, a.ID, biliWorkItem{BVID: workID}, targets, &snapshot)
		if scan.Err() != nil {
			return nil, scan.Err()
		}
		if err != nil {
			return nil, err
		}
		if err := check(); err != nil {
			return nil, err
		}
		if err := saveBiliBrowseComments(scan, db, a.Scope, workID, snapshot, observed, nil); err != nil {
			return nil, err
		}
		return targets, reserveBiliReview(scan, db, a.Scope, workID, events, targets)
	}()
	if err != nil {
		return err
	}
	needs, err := readBiliReviewTargets(ctx, db, a.Scope, workID, targets, replace)
	if err != nil || len(needs) == 0 {
		return err
	}
	progress("understanding", len(needs), 0)
	recognitionCtx, stopRecognition := context.WithTimeout(ctx, 5*time.Minute)
	work, err := b.creatorReplyContext(recognitionCtx, c.chat.home, a, workID)
	recognitionErr := recognitionCtx.Err()
	stopRecognition()
	if recognitionErr != nil {
		return recognitionErr
	}
	if err != nil {
		return err
	}
	interpretCtx, stopInterpretation := context.WithTimeout(ctx, 45*time.Second)
	work, _ = c.chat.loadCreatorUnderstanding(interpretCtx, a, work, true, check)
	stopInterpretation()
	batchSize := 12
	if settings, err := c.chat.models.View(); err == nil {
		batchSize = max(1, min(16, settings.MaxTokens/64))
	}
	progress("drafting", len(needs), 0)
	return fillBiliReplyDrafts(ctx, needs, batchSize, func(batchCtx context.Context, batch []creatorReplyTarget) ([]creatorReplyDraft, error) {
		if err := check(); err != nil {
			return nil, err
		}
		return generateCreatorReplies(batchCtx, c.chat, a, work, batch, true)
	}, func(drafts []creatorReplyDraft) error {
		if !b.interestAccountCurrent(c.chat.home, a) {
			return errors.New("B 站账号或应用状态已变化")
		}
		saveCtx, cancelSave := context.WithTimeout(c.chat.ctx, 8*time.Second)
		defer cancelSave()
		for _, draft := range drafts {
			if _, err := db.ExecContext(saveCtx, "UPDATE event SET draft=? WHERE scope=? AND work=? AND id=? AND reply_state='review'",
				draft.Text, a.Scope, workID, draft.ID); err != nil {
				return err
			}
		}
		return nil
	}, func(processed int) { progress("drafting", len(needs), processed) })
}

func reserveBiliReview(ctx context.Context, db *sql.DB, scope, workID string, events []creatorComment, targets map[string]creatorReplyTarget) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := creatorledger.CollectTx(ctx, tx, scope, events, time.Now()); err != nil {
		return err
	}
	ids := make([]string, 0, len(targets))
	for id := range targets {
		ids = append(ids, id)
	}
	known, _ := json.Marshal(ids)
	// Reserve the still-unanswered targets while the lane is held. Later scheduler
	// runs can continue other comments, while this review survives timeouts.
	if _, err = tx.ExecContext(ctx, `UPDATE event AS e SET
 draft=CASE WHEN reply_state='review' THEN draft ELSE '' END,reply_state='review'
 WHERE scope=? AND work=? AND can_reply AND operation=''
 AND reply_state IN ('off','queued','failed','skipped','comments_closed','review','cancelled','unavailable','filtered')
 AND NOT `+creatorledger.KeywordMatchSQL+`
 AND (reply_state<>'queued' OR EXISTS(SELECT 1 FROM round WHERE id=e.round AND NOT manual))
 AND id IN (SELECT value FROM json_each(?))`, scope, workID, string(known)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE event SET reply_state='skipped',draft=''
 WHERE scope=? AND work=? AND reply_state='review' AND id NOT IN (SELECT value FROM json_each(?))`,
		scope, workID, string(known)); err != nil {
		return err
	}
	return tx.Commit()
}

func readBiliReviewTargets(ctx context.Context, db *sql.DB, scope, work string, targets map[string]creatorReplyTarget, replace bool) ([]creatorReplyTarget, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM event WHERE scope=? AND work=? AND reply_state='review' AND (? OR draft='') ORDER BY time,id`, scope, work, replace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var needs []creatorReplyTarget
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if target, ok := targets[id]; ok {
			needs = append(needs, target)
		}
	}
	return needs, rows.Err()
}

func creatorApprovedRoundID(scope, work string, now time.Time) string {
	return localCheckpointKey("bili-approved-review-v1", scope, work, now.UnixNano())
}

func queueBiliApprovedReplies(ctx context.Context, db *sql.DB, scope, work string, drafts []creatorReplyDraft, now time.Time) (int64, error) {
	return queueCreatorApprovedReplies(ctx, db, scope, work, drafts, now, false)
}

func queueCreatorApprovedReplies(ctx context.Context, db *sql.DB, scope, work string, drafts []creatorReplyDraft, now time.Time, douyin bool) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id := creatorApprovedRoundID(scope, work, now)
	held := "e.scope=? AND e.work=? AND e.id=? AND e.reply_state='review' AND e.operation='' AND NOT " + creatorledger.KeywordMatchSQL
	if douyin {
		held = "e.scope=? AND e.work=? AND e.root=? AND e.reply_state='review' AND e.operation='' AND EXISTS(SELECT 1 FROM douyin_review_target t WHERE t.scope=e.scope AND t.work=e.work AND t.id=e.id)"
	}
	var count int64
	for _, draft := range drafts {
		if _, err := tx.ExecContext(ctx, `INSERT INTO manual_action_delay(scope,work,id,like_after,reply_after)
 SELECT e.scope,e.work,e.id, CASE WHEN e.like_state<>'queued' THEN 0
 WHEN r.manual THEN COALESCE(d.like_after,0) ELSE MAX(r.start,r.next) END,0
 FROM event e JOIN round r ON r.id=e.round LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
 WHERE `+held+` ON CONFLICT(scope,work,id) DO UPDATE SET like_after=excluded.like_after,reply_after=0`,
			scope, work, draft.ID); err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx, "UPDATE event AS e SET round=?,reply_state='queued',draft=? WHERE "+held, id, draft.Text, scope, work, draft.ID)
		if err != nil {
			return 0, err
		}
		added, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		count += added
	}
	if count == 0 {
		return 0, nil
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO round(id,scope,work,start,due,next,manual,state) VALUES(?,?,?,?,?,?,1,'pending')",
		id, scope, work, now.Unix(), now.Unix(), now.Unix()+int64(6+rand.IntN(10))); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM round WHERE scope=? AND work=? AND NOT EXISTS(SELECT 1 FROM event WHERE event.round=round.id)", scope, work); err != nil {
		return 0, err
	}
	return count, tx.Commit()
}

func (b *biliWorkbench) sendReviewReply(ctx context.Context, data, fish, owner string, in biliWorkbenchInput) (any, error) {
	if in.Action != "reply" || in.Kind != "video" || !validCreatorWorkID("bilibili", in.BVID) ||
		!biliInteger.MatchString(in.AccountMID) || !biliInteger.MatchString(in.Target) || !biliInteger.MatchString(in.Root) {
		return nil, errors.New("待审回复目标无效")
	}
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		return nil, errors.New("待审记录暂不可读")
	}
	defer db.Close()

	scope := localCheckpointKey("creator-automation-v1", fish, owner, "bilibili", in.AccountMID)
	operation := "direct:" + in.RequestID
	const key = "scope=? AND work=? AND root=? AND id=?"
	args := []any{scope, in.BVID, in.Root, in.Target}
	in.expectedMID = in.AccountMID
	in.beforeWrite = func() error {
		res, err := db.ExecContext(ctx, "UPDATE event SET reply_state='uncertain',operation=? WHERE "+key+" AND reply_state='review' AND operation=''",
			operation, scope, in.BVID, in.Root, in.Target)
		if err != nil {
			return errors.New("无法登记单条发送")
		}
		if count, err := res.RowsAffected(); err != nil || count != 1 {
			return errors.New("此评论已离开待审列表，请刷新")
		}
		return nil
	}
	out, err := b.execute(ctx, in)
	if err != nil {
		return out, err
	}
	receipt := biliMap(out)
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	switch {
	case receipt["target_unavailable"] == true:
		_, err = db.ExecContext(save, "UPDATE event SET reply_state='unavailable',operation='',draft='' WHERE "+key+
			" AND (reply_state='review' OR (reply_state='uncertain' AND operation=?))",
			append(args, operation)...)
	case receipt["state"] == "accepted":
		text := strings.TrimSpace(in.Message)
		if biliMap(receipt["result"])["already_replied"] == true {
			text = ""
		}
		_, err = db.ExecContext(save, "UPDATE event SET reply_state='accepted',operation='',draft=? WHERE "+key+
			" AND (reply_state='review' OR reply_state='queued' OR (reply_state='uncertain' AND operation=?))",
			text, scope, in.BVID, in.Root, in.Target, operation)
	case receipt["state"] == "not_submitted" || receipt["state"] == "comments_closed":
		_, err = db.ExecContext(save, "UPDATE event SET reply_state='review',operation='' WHERE "+key+" AND operation=?",
			append(args, operation)...)
	}
	if err != nil {
		receipt["round_warning"] = "发送回执已保留，待审状态暂未同步"
	}
	return out, nil
}
