package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"wechat-bot/internal/workspacefs"
)

// Open is for the authorized owner of the active ledger. Migration previews
// use Snapshot and cannot run schema updates or retire older jobs.
func Open(ctx context.Context, dir string) (*sql.DB, error) {
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	const name = "rounds.sqlite"
	info, err := root.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if info != nil && !info.Mode().IsRegular() {
		return nil, errors.New("创作者回合账本文件类型无效")
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL;"+Schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := RetireBiliAutomaticCleanup(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// Only legacy Bilibili cleanup records identify these rounds. Leave mixed rounds and the four-field deletion log intact.
func RetireBiliAutomaticCleanup(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version >= 1 {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE round SET state='hidden',next=0,reason='空间清理改为手动'
 WHERE manual=0 AND state<>'hidden'
 AND EXISTS (SELECT 1 FROM event e JOIN bili_cleanup_target c ON c.scope=e.scope AND c.work=e.work AND c.id=e.id
             WHERE e.scope=round.scope AND e.round=round.id)
 AND NOT EXISTS (SELECT 1 FROM event e WHERE e.scope=round.scope AND e.round=round.id
                 AND (e.like_state<>'off' OR e.reply_state NOT IN ('off','deleted') OR e.draft<>'' OR e.operation<>''));
 UPDATE bili_cleanup_target SET state='retired' WHERE state='queued';
 UPDATE bili_cleanup_config SET enabled=0 WHERE enabled<>0;
 PRAGMA user_version=1;`); err != nil {
		return err
	}
	return tx.Commit()
}
