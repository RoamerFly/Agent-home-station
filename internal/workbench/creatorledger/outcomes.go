package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

func SkipComment(ctx context.Context, db *sql.DB, scope, round string, event Comment) error {
	result, err := db.ExecContext(ctx, "UPDATE event SET like_state=CASE WHEN like_state='queued' THEN 'skipped' ELSE like_state END,reply_state=CASE WHEN reply_state='queued' AND operation='' THEN 'skipped' ELSE reply_state END WHERE scope=? AND round=? AND work=? AND id=? AND EXISTS(SELECT 1 FROM round r WHERE r.id=event.round AND r.scope=event.scope AND r.state IN ('running','pending'))",
		scope, round, event.Work, event.ID)
	return oneReply(result, err)
}

func SaveOutcome(ctx context.Context, db *sql.DB, scope string, event Comment, field, state string) error {
	switch field {
	case "like_state", "reply_state", "draft", "operation":
	default:
		return errors.New("unknown creator outcome")
	}
	query := fmt.Sprintf("UPDATE event SET %s=? WHERE scope=? AND work=? AND id=?", field)
	if field == "draft" || field == "reply_state" && state == "skipped" {
		query += " AND reply_state='queued'"
	}
	_, err := db.ExecContext(ctx, query, state, scope, event.Work, event.ID)
	return err
}
func ActionQueued(ctx context.Context, db *sql.DB, scope, round string, event Comment, field string) (bool, error) {
	var like, reply, draft string
	err := db.QueryRowContext(ctx, "SELECT like_state,reply_state,draft FROM event WHERE scope=? AND round=? AND work=? AND id=? AND EXISTS(SELECT 1 FROM round r WHERE r.scope=event.scope AND r.id=event.round AND r.state IN ('running','pending'))",
		scope, round, event.Work, event.ID).Scan(&like, &reply, &draft)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return (field == "like_state" && like == "queued") || (field == "reply_state" && reply == "queued" && (event.Draft == "" || draft == event.Draft)), err
}

// An independent workbench may have settled this target while the station
// was waiting. Never attribute its reply to an unsent station draft.
func SettleSharedOutcome(ctx context.Context, db *sql.DB, scope, round string, event Comment, field, state string) error {
	if state != "accepted" && state != "uncertain" && state != "manual_unliked" {
		return errors.New("本机互动结果无效")
	}
	var query string
	args := []any{state, scope, round, event.Work, event.ID}
	switch field {
	case "like_state":
		query = "UPDATE event SET like_state=? WHERE scope=? AND round=? AND work=? AND id=? AND like_state='queued'"
	case "reply_state":
		if state == "manual_unliked" {
			return errors.New("本机回复结果无效")
		}
		query = "UPDATE event SET reply_state=?,draft='' WHERE scope=? AND round=? AND work=? AND id=? AND reply_state='queued'"
		if event.Draft != "" {
			query += " AND draft=?"
			args = append(args, event.Draft)
		}
	default:
		return errors.New("未知的互动操作")
	}
	_, err := db.ExecContext(ctx, query, args...)
	return err
}

// BiliReceipt is the outcome of one authorized attempt, never a command to retry.
type BiliReceipt struct {
	State, Prior, Failure     string
	Missing, Closed, Answered bool
}

// SettleBili applies a late result only to the action that originated it.
// A newer round, a human decision or an edited draft must survive a replay.
func SettleBili(ctx context.Context, db *sql.DB, scope, round string, event Comment, field string, r BiliReceipt) error {
	if round == "" || field != "like_state" && field != "reply_state" {
		return errors.New("未知的互动操作")
	}
	if r.Prior != "" {
		return SettleSharedOutcome(ctx, db, scope, round, event, field, r.Prior)
	}
	if r.Missing {
		return markBiliUnavailable(ctx, db, scope, event, round, field)
	}
	state := "uncertain"
	switch {
	case r.Closed:
		state = "comments_closed"
	case r.State == "not_submitted":
		if r.Failure == "" {
			return errors.New("互动未提交，请核对原操作")
		}
		return errors.New(r.Failure)
	case r.State == "accepted":
		if field == "reply_state" && r.Answered {
			return SettleSharedOutcome(ctx, db, scope, round, event, field, "accepted")
		}
		state = "accepted"
	}
	query := "UPDATE event SET like_state=? WHERE scope=? AND round=? AND work=? AND id=? AND like_state='queued'"
	args := []any{state, scope, round, event.Work, event.ID}
	if field == "reply_state" {
		query = "UPDATE event SET reply_state=? WHERE scope=? AND round=? AND work=? AND id=? AND reply_state='queued' AND draft=?"
		args = append(args, event.Draft)
	}
	_, err := db.ExecContext(ctx, query, args...)
	return err
}
