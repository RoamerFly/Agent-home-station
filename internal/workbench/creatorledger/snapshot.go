// Package creatorledger reads legacy account histories without applying
// schema changes, creating a new ledger or resuming any historical work.
package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
	"wechat-bot/internal/workspacefs"
)

// Snapshot skips an absent optional ledger. Existing files must be readable.
func Snapshot(ctx context.Context, file string, read func(*sql.Tx) error) error {
	root, err := workspacefs.OpenPath(filepath.Dir(file))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Base(file)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		st, err := root.Lstat(name + suffix)
		if errors.Is(err, os.ErrNotExist) {
			if suffix == "" {
				return nil
			}
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return errors.New("旧账本路径异常")
		}
	}
	path, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String()+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := read(tx); err != nil {
		return err
	}
	return tx.Commit()
}
