package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

func SkipComment(ctx context.Context, db *sql.DB, scope string, event Comment) error {
	_, err := db.ExecContext(ctx, "UPDATE event SET like_state=CASE WHEN like_state='queued' THEN 'skipped' ELSE like_state END,reply_state=CASE WHEN reply_state='queued' AND operation='' THEN 'skipped' ELSE reply_state END WHERE scope=? AND work=? AND id=?",
		scope, event.Work, event.ID)
	return err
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
	var like, reply string
	err := db.QueryRowContext(ctx, "SELECT like_state,reply_state FROM event WHERE scope=? AND round=? AND work=? AND id=?",
		scope, round, event.Work, event.ID).Scan(&like, &reply)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return (field == "like_state" && like == "queued") || (field == "reply_state" && reply == "queued"), err
}

// An independent workbench may have settled this target while the station
// was waiting. Never attribute its reply to an unsent station draft.
func SettleSharedOutcome(ctx context.Context, db *sql.DB, scope, round string, event Comment, field, state string) error {
	if state != "accepted" && state != "uncertain" && state != "manual_unliked" {
		return errors.New("本机互动结果无效")
	}
	var query string
	switch field {
	case "like_state":
		query = "UPDATE event SET like_state=? WHERE scope=? AND round=? AND work=? AND id=? AND like_state='queued'"
	case "reply_state":
		if state == "manual_unliked" {
			return errors.New("本机回复结果无效")
		}
		query = "UPDATE event SET reply_state=?,draft='' WHERE scope=? AND round=? AND work=? AND id=? AND reply_state='queued'"
	default:
		return errors.New("未知的互动操作")
	}
	_, err := db.ExecContext(ctx, query, state, scope, round, event.Work, event.ID)
	return err
}
