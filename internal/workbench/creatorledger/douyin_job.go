package creatorledger

import (
	"context"
	"database/sql"
	"errors"
)

var ErrReplyChanged = errors.New("原回合、草稿或回复任务已变化，请核对原记录")

// BindDouyinReply records the original platform job before any submission.
// Reopening the same job is safe, but replacing it requires a new decision.
func BindDouyinReply(ctx context.Context, db *sql.DB, scope, round string, e Comment) error {
	if e.Operation == "" || e.Draft == "" || round == "" {
		return ErrReplyChanged
	}
	result, err := db.ExecContext(ctx, `UPDATE event SET operation=? WHERE scope=? AND round=? AND work=? AND id=?
 AND reply_state='queued' AND draft=? AND operation IN ('',?)`, e.Operation, scope, round, e.Work, e.ID, e.Draft, e.Operation)
	return oneReply(result, err)
}

func oneReply(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrReplyChanged
	}
	return nil
}

// SettleDouyinReply cannot attach a delayed result to a replaced job or round.
func SettleDouyinReply(ctx context.Context, db *sql.DB, scope, round string, e Comment, state string) error {
	switch state {
	case "accepted", "failed", "skipped", "uncertain":
	default:
		return ErrReplyChanged
	}
	if e.Operation == "" || round == "" {
		return ErrReplyChanged
	}
	return oneReply(db.ExecContext(ctx, `UPDATE event SET reply_state=? WHERE scope=? AND round=? AND work=? AND id=?
 AND reply_state='queued' AND operation=? AND draft=?`, state, scope, round, e.Work, e.ID, e.Operation, e.Draft))
}

// A previous verified reply must replace the unsent text and its state together.
func MatchDouyinReply(ctx context.Context, db *sql.DB, scope, round string, e Comment, job, text string) error {
	if job == "" || text == "" || round == "" {
		return ErrReplyChanged
	}
	return oneReply(db.ExecContext(ctx, `UPDATE event SET draft=?,operation=?,reply_state='accepted'
 WHERE scope=? AND round=? AND work=? AND id=? AND reply_state='queued' AND draft=? AND operation IN ('',?)`, text, job, scope, round, e.Work, e.ID, e.Draft, job))
}
