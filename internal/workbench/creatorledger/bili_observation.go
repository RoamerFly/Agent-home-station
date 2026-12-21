package creatorledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
	"wechat-bot/internal/workbench/browsecache"
)

type BiliObservation struct {
	Snapshot any
	Observed int64
	Events   []Comment
	Closed   bool
	// nil means automatic collection. An empty non-nil set retires old reviews.
	Review map[string]ReplyTarget
}

// CommitBiliScan keeps the displayed snapshot, event ledger and review queue
// together. A superseded observation cannot close a newer comment area.
func CommitBiliScan(ctx context.Context, db *sql.DB, scope, work string, scan BiliObservation) error {
	if scope == "" || work == "" || scan.Observed <= 0 || scan.Snapshot == nil || scan.Closed && (len(scan.Events) != 0 || scan.Review != nil) {
		return errors.New("评论扫描来源无效")
	}
	for _, event := range scan.Events {
		if event.Work != work || event.ID == "" || event.Danmaku {
			return errors.New("评论与扫描作品不匹配")
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	updated, err := browsecache.WriteTx(ctx, tx, scope, "bili-comments", work, "", scan.Snapshot, scan.Observed)
	if err != nil {
		return err
	}
	if !updated {
		return errors.New("已有更新的评论记录，请刷新后重试")
	}
	if scan.Closed {
		if err := closeBiliComments(ctx, tx, scope, work); err != nil {
			return err
		}
	} else {
		if err := CollectTx(ctx, tx, scope, scan.Events, time.Now()); err != nil {
			return err
		}
		if scan.Review != nil {
			if err := reserveReview(ctx, tx, scope, work, scan.Review); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// BiliReviewEligibleSQL excludes ignored comments from one-click review operations.
const BiliReviewEligibleSQL = `NOT EXISTS (
 SELECT 1 FROM bili_review_ignore i WHERE i.scope=e.scope AND i.work=e.work AND i.id=e.id)`

func reserveReview(ctx context.Context, tx *sql.Tx, scope, workID string, targets map[string]ReplyTarget) error {
	ids := make([]string, 0, len(targets))
	for id := range targets {
		ids = append(ids, id)
	}
	known, _ := json.Marshal(ids)
	// Reserve the still-unanswered targets while the lane is held. Later scheduler
	// runs can continue other comments, while this review survives timeouts.
	if _, err := tx.ExecContext(ctx, `UPDATE event AS e SET
 draft=CASE WHEN reply_state='review' THEN draft ELSE '' END,reply_state='review'
 WHERE scope=? AND work=? AND can_reply AND operation=''
 AND reply_state IN ('off','queued','failed','skipped','comments_closed','review','cancelled','unavailable','filtered')
 AND `+BiliReviewEligibleSQL+` AND NOT `+KeywordMatchSQL+`
 AND (reply_state<>'queued' OR EXISTS(SELECT 1 FROM round WHERE id=e.round AND NOT manual))
 AND id IN (SELECT value FROM json_each(?))`, scope, workID, string(known)); err != nil {
		return err
	}
	// Legacy nested drafts are now manual-only. A roots-only scan has no
	// authority to discard them just because they are absent from targets.
	if _, err := tx.ExecContext(ctx, `UPDATE event SET reply_state='skipped',draft=''
 WHERE scope=? AND work=? AND reply_state='review' AND (id=root OR draft='') AND id NOT IN (SELECT value FROM json_each(?))`,
		scope, workID, string(known)); err != nil {
		return err
	}
	return nil
}
