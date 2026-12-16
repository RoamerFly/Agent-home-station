package creatorledger

import (
	"context"
	"database/sql"
	"time"
)

// A round may include several works. Only an active event can authorize
// reading or advancing its private locator, including after a restart.
const activeWork = `SELECT 1 FROM round r JOIN event e ON e.round=r.id AND e.scope=r.scope
 WHERE r.scope=? AND r.id=? AND e.work=? AND r.state IN ('running','pending') AND e.reply_state='queued'`

func DouyinLocation(ctx context.Context, db *sql.DB, scope, round, work, day string, now time.Time) (content string, resume bool, err error) {
	var updated int64
	var valid bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(`+activeWork+`),COALESCE(s.content,''),COALESCE(s.updated,0)
 FROM (SELECT 1) LEFT JOIN work_stage s ON s.round=? AND s.work=? AND s.day=?`, scope, round, work, round, work, day).Scan(&valid, &content, &updated)
	if err != nil {
		return "", false, err
	}
	if !valid {
		return "", false, ErrReplyChanged
	}
	if updated <= 0 || updated > now.Unix() || now.Sub(time.Unix(updated, 0)) >= 19*time.Minute {
		return "", false, nil
	}
	return content, content == "", nil
}

func SaveDouyinLocation(ctx context.Context, db *sql.DB, scope, round, work, day, content string, now time.Time) error {
	return oneReply(db.ExecContext(ctx, `INSERT INTO work_stage(round,work,day,content,updated)
 SELECT ?,?,?,?,? WHERE EXISTS(`+activeWork+`)
 ON CONFLICT(round,work,day) DO UPDATE SET content=excluded.content,updated=excluded.updated
 WHERE work_stage.updated<=excluded.updated AND (work_stage.content='' OR work_stage.content=excluded.content OR work_stage.updated<=excluded.updated-1140)`,
		round, work, day, content, now.Unix(), scope, round, work))
}

func RecordDouyinTarget(ctx context.Context, db *sql.DB, scope, round string, e Comment, root, text string) error {
	if root == "" {
		return ErrReplyChanged
	}
	return oneReply(db.ExecContext(ctx, `UPDATE event SET text=?,root=? WHERE scope=? AND round=? AND work=? AND id=? AND root=? AND text=?
 AND (draft='' OR (root=? AND text=?)) AND (like_state='queued' OR reply_state='queued')
 AND EXISTS(SELECT 1 FROM round r WHERE r.id=event.round AND r.scope=event.scope AND r.state IN ('running','pending'))`,
		text, root, scope, round, e.Work, e.ID, e.Root, e.Text, root, text))
}

func PriorDouyinReply(ctx context.Context, db *sql.DB, scope string, e Comment) (bool, error) {
	var prior bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM event WHERE scope=? AND work=? AND root=? AND id<>?
 AND (operation<>'' OR reply_state IN ('accepted','uncertain')))`, scope, e.Work, e.Root, e.ID).Scan(&prior)
	return prior, err
}

func DouyinReplyPermission(ctx context.Context, db *sql.DB, scope, round, work, notice, job, draft string) (manual bool, after int64, err error) {
	err = db.QueryRowContext(ctx, `SELECT r.manual,COALESCE(d.reply_after,0) FROM round r JOIN event e ON e.round=r.id
 LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
 WHERE r.scope=? AND r.id=? AND r.state IN ('running','pending') AND e.scope=r.scope AND e.work=? AND e.id=? AND e.reply_state='queued' AND e.operation=? AND e.draft=?`,
		scope, round, work, notice, job, draft).Scan(&manual, &after)
	return
}
