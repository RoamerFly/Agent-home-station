package station

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"wechat-bot/internal/workspacefs"
)

// Keep the first local receipt time across refreshes and workstation restarts.
// Only keys and timestamps are stored here; the platform still owns the text.
func (b *biliWorkbench) recordCreatorCommentReceipts(ctx context.Context, mid, workID string, payload map[string]any) error {
	rows, _ := payload["replies"].([]any)
	if len(rows) == 0 {
		return nil
	}
	root, err := workspacefs.EnsurePath(b.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	const name = "creator-comment-receipts.sqlite"
	info, err := root.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info != nil && !info.Mode().IsRegular() {
		return errors.New("B 站评论接收记录文件类型无效")
	}
	db, err := sql.Open("sqlite", filepath.Join(b.dir, name))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA busy_timeout=5000"); err != nil {
		return err
	}
	if _, err = db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS receipt (account TEXT, work TEXT, comment TEXT, observed TEXT NOT NULL, PRIMARY KEY(account, work, comment))"); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, value := range rows {
		row := biliMap(value)
		id := biliString(row["rpid_str"])
		if id == "" {
			id = biliString(row["rpid"])
		}
		if !biliInteger.MatchString(id) {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO receipt(account,work,comment,observed) VALUES(?,?,?,?) ON CONFLICT DO NOTHING", mid, workID, id, now); err != nil {
			return err
		}
		var received string
		if err := tx.QueryRowContext(ctx, "SELECT observed FROM receipt WHERE account=? AND work=? AND comment=?", mid, workID, id).Scan(&received); err != nil {
			return err
		}
		row["first_observed_at"] = received
	}
	return tx.Commit()
}
