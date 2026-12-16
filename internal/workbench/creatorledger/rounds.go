package creatorledger

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"wechat-bot/internal/workbench/biliplatform"
)

var ErrCursor = errors.New("执行回合页码已失效，请重新打开当天记录")

// List returns a keyset page. The anchor may have been hidden between reads.
// Same-second starts are ordered by ID, even across a page boundary.
func List(ctx context.Context, db *sql.DB, scope string, day time.Time, after string, limit int) ([]Round, string, error) {
	if limit <= 0 {
		return nil, "", ErrCursor
	}
	from, to := day.Unix(), day.AddDate(0, 0, 1).Unix()
	before := to
	if after != "" {
		if !ValidRoundID(after) {
			return nil, "", ErrCursor
		}
		err := db.QueryRowContext(ctx, "SELECT start FROM round WHERE scope=? AND id=? AND start>=? AND start<?", scope, after, from, to).Scan(&before)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", ErrCursor
		}
		if err != nil {
			return nil, "", err
		}
	}
	if err := Settle(ctx, db, scope, time.Now()); err != nil {
		return nil, "", err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,work,start,due,manual,state,reason,attempts,next FROM round
 WHERE scope=? AND state<>'hidden' AND start>=? AND start<? AND (start<? OR (start=? AND id>?))
 ORDER BY start DESC,id LIMIT ?`, scope, from, to, before, before, after, int64(limit)+1)
	if err != nil {
		return nil, "", err
	}
	result, err := readRoundRows(rows)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(result) > limit {
		result = result[:limit]
		next = result[limit-1].ID
	}
	for i := range result {
		if err := LoadComments(ctx, db, scope, &result[i]); err != nil {
			return nil, "", err
		}
	}
	return result, next, nil
}

func Settle(ctx context.Context, db *sql.DB, scope string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE event SET
like_state=CASE WHEN like_state='queued' THEN 'failed' ELSE like_state END,
reply_state=CASE WHEN reply_state='queued' THEN CASE WHEN operation='' THEN 'failed' ELSE 'uncertain' END ELSE reply_state END
WHERE scope=? AND round IN (SELECT id FROM round WHERE scope=? AND state IN ('pending','running') AND attempts>=?)`, scope, scope, MaxAttempts); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE round SET state='completed',next=0,reason=CASE
WHEN attempts>=? THEN '自动处理已停止：' || COALESCE(NULLIF(reason,''),'重试次数已用完')
WHEN EXISTS(SELECT 1 FROM event WHERE event.round=round.id AND event.scope=round.scope AND (like_state='uncertain' OR reply_state='uncertain')) THEN '已停止自动处理，平台回执未确认'
WHEN EXISTS(SELECT 1 FROM event WHERE event.round=round.id AND event.scope=round.scope AND (like_state='failed' OR reply_state='failed')) THEN '部分互动失败'
ELSE '' END
WHERE scope=? AND state IN ('pending','running') AND (attempts>=? OR
 (due<=? AND NOT EXISTS(SELECT 1 FROM event WHERE event.round=round.id AND event.scope=round.scope AND (like_state='queued' OR reply_state='queued'))))`,
		MaxAttempts, scope, MaxAttempts, now.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func ValidRoundID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 64 && err == nil
}

func ChangeState(ctx context.Context, db *sql.DB, scope, id, action string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if action != "round-hide" && action != "round-cancel" {
		return errors.New("未知的回合操作")
	}
	if action == "round-hide" {
		result, err := tx.ExecContext(ctx, "UPDATE round SET state='hidden' WHERE scope=? AND id=? AND state IN ('completed','cancelled','hidden')", scope, id)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return errors.New("请先取消仍在执行的回合")
		}
		return tx.Commit()
	}
	result, err := tx.ExecContext(ctx, `UPDATE round SET state='cancelled',reason=CASE
 WHEN EXISTS(SELECT 1 FROM event e WHERE e.scope=round.scope AND e.round=round.id AND
 (e.like_state='uncertain' OR e.reply_state='uncertain' OR (e.reply_state='queued' AND e.operation<>'')))
 THEN '已停止后续操作，已有互动结果待核对' ELSE '已取消未提交的互动' END,next=0
 WHERE scope=? AND id=? AND state IN ('pending','running','cancelled')`, scope, id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errors.New("回合已结束或不存在，请刷新")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE event SET
like_state=CASE WHEN like_state='queued' THEN 'cancelled' ELSE like_state END,
reply_state=CASE WHEN reply_state='queued' AND operation<>'' THEN 'uncertain'
 WHEN reply_state='queued' THEN 'cancelled' ELSE reply_state END
WHERE scope=? AND round=?`, scope, id); err != nil {
		return err
	}
	return tx.Commit()
}

func MarkBiliUnavailable(ctx context.Context, db *sql.DB, scope string, event Comment) error {
	return markBiliUnavailable(ctx, db, scope, event, "", "")
}
func markBiliUnavailable(ctx context.Context, db *sql.DB, scope string, event Comment, round, field string) error {
	_, err := db.ExecContext(ctx, `UPDATE event SET
like_state=CASE WHEN like_state IN ('queued','failed') THEN 'unavailable' ELSE like_state END,
reply_state=CASE WHEN reply_state IN ('queued','review','off','failed') THEN 'unavailable' ELSE reply_state END,
draft=CASE WHEN reply_state IN ('queued','review','off','failed') THEN '' ELSE draft END
WHERE scope=? AND work=? AND id=? AND operation='' AND (?='' OR (round=? AND draft=? AND
 ((?='like_state' AND like_state='queued') OR (?='reply_state' AND reply_state='queued'))))`, scope, event.Work, event.ID, round, round, event.Draft, field, field)
	return err
}

func readRoundRows(rows *sql.Rows) ([]Round, error) {
	defer rows.Close()
	result := []Round{}
	for rows.Next() {
		var row Round
		if err := rows.Scan(&row.ID, &row.Work, &row.Start, &row.Due, &row.Manual, &row.State, &row.Reason, &row.Attempts, &row.Next); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func LoadComments(ctx context.Context, db *sql.DB, scope string, result *Round) error {
	rows, err := db.QueryContext(ctx, `SELECT e.work,e.id,e.root,e.text,e.author,e.time,e.seen,e.like_state,e.reply_state,e.draft,e.operation,e.can_like,e.can_reply,
 COALESCE(d.like_after,0),COALESCE(d.reply_after,0),COALESCE(m.images,''),COALESCE(n.mentions,'') FROM event e
 LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
 LEFT JOIN bili_comment_media m ON m.scope=e.scope AND m.work=e.work AND m.id=e.id
 LEFT JOIN bili_comment_mentions n ON n.scope=e.scope AND n.work=e.work AND n.id=e.id
 WHERE e.scope=? AND e.round=? ORDER BY e.seen,e.id`, scope, result.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	result.Comments = []Comment{}
	for rows.Next() {
		var event Comment
		var images, mentions string
		if err := rows.Scan(&event.Work, &event.ID, &event.Root, &event.Text, &event.Author, &event.Time, &event.Seen,
			&event.Like, &event.Reply, &event.Draft, &event.Operation, &event.CanLike, &event.CanReply, &event.LikeAfter, &event.ReplyAfter, &images, &mentions); err != nil {
			return err
		}
		if images != "" {
			_ = json.Unmarshal([]byte(images), &event.Images)
		}
		if mentions != "" {
			_ = json.Unmarshal([]byte(mentions), &event.Mentions)
		}
		_, _, event.Danmaku = biliplatform.DanmakuTarget(event.ID)
		result.Comments = append(result.Comments, event)
	}
	return rows.Err()
}

func Due(ctx context.Context, db *sql.DB, scope string, setting Settings, now time.Time) (*Round, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.id,r.work,r.start,r.due,r.manual,r.state,r.reason,r.attempts,r.next FROM round r
WHERE r.scope=? AND r.state IN ('running','pending') AND r.start<=? AND r.next<=? AND r.attempts<?
AND EXISTS(SELECT 1 FROM event e LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
 WHERE e.round=r.id AND e.scope=r.scope AND ((e.like_state='queued' AND ((r.manual AND COALESCE(d.like_after,0)=0) OR ((CASE WHEN e.id LIKE 'dm:%' THEN ? ELSE ? END) AND COALESCE(d.like_after,0)<=?)))
 OR (e.reply_state='queued' AND (e.operation<>'' OR (r.manual AND COALESCE(d.reply_after,0)=0) OR (? AND COALESCE(d.reply_after,0)<=?)))))
ORDER BY r.manual DESC,r.due,r.id LIMIT 1`, scope, now.Unix(), now.Unix(), MaxAttempts, setting.DanmakuLikes, setting.Likes, now.Unix(), setting.Replies, now.Unix())
	if err != nil {
		return nil, err
	}
	list, err := readRoundRows(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	row := &list[0]
	return row, LoadComments(ctx, db, scope, row)
}
