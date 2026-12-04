package station

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

func syncBiliHumanAction(ctx context.Context, data, scope string, in biliWorkbenchInput) error {
	db, err := openCreatorLedger(ctx, data)
	if err != nil {
		return err
	}
	defer db.Close()
	work := biliBV.FindString(in.BVID)
	target := in.Target
	if target == "" {
		target = in.Root
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	state, text := "accepted", ""
	if in.Action == "like" && !in.Liked {
		state = "manual_unliked"
	}
	if in.Action == "reply" {
		text = strings.TrimSpace(in.Message)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO bili_human_action(scope,work,id,root,kind,state,reply_text) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(scope,work,id,root,kind) DO UPDATE SET state=excluded.state,reply_text=excluded.reply_text`,
		scope, work, target, in.Root, in.Action, state, text); err != nil {
		return err
	}
	switch in.Action {
	case "like":
		_, err = tx.ExecContext(ctx, "UPDATE event SET like_state=? WHERE scope=? AND work=? AND id=? AND root=?", state, scope, work, target, in.Root)
	case "delete":
		_, err = tx.ExecContext(ctx, `UPDATE event SET
 like_state=CASE WHEN like_state='queued' THEN 'skipped' ELSE like_state END,
 reply_state=CASE WHEN reply_state='accepted' THEN 'accepted' ELSE 'deleted' END,draft=CASE WHEN reply_state='accepted' THEN draft ELSE '' END
 WHERE scope=? AND work=? AND root=? AND (id=? OR ?=?)`, scope, work, in.Root, target, target, in.Root)
	case "reply":
		_, err = tx.ExecContext(ctx, "UPDATE event SET reply_state='accepted',draft=? WHERE scope=? AND work=? AND id=? AND root=?",
			text, scope, work, target, in.Root)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Recent successful submissions can precede their appearance in the public
// thread. Keep receipt-backed copies separate from rows returned by the thread.
func (b *biliWorkbench) recentBiliThreadReplies(ctx context.Context, mid, work, root string, now time.Time) []map[string]any {
	dir := filepath.Join(b.dir, "operations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type receipt struct {
		acceptedAt time.Time
		row        map[string]any
	}
	var found []receipt
	deleted := map[string]time.Time{}
	cutoff := now.Add(-24 * time.Hour)
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(cutoff) || info.Size() > 8<<20 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var op map[string]any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&op) != nil || op["state"] != "accepted" || op["account_mid"] != mid ||
			op["kind"] != "video" || op["bvid"] != work || op["root"] != root {
			continue
		}
		switch op["action"] {
		case "reply":
			reply := biliMap(biliMap(op["result"])["reply"])
			id := biliCommentID(reply, "rpid")
			replyRoot := biliCommentID(reply, "root")
			if !biliInteger.MatchString(id) || replyRoot != "" && replyRoot != root ||
				strings.TrimSpace(biliString(biliMap(reply["content"])["message"])) == "" {
				continue
			}
			found = append(found, receipt{acceptedAt: info.ModTime(), row: reply})
		case "delete":
			target := biliString(op["target"])
			// Older receipts without a target do not establish which row was removed.
			if target == "" {
				target = root
			}
			if info.ModTime().After(deleted[target]) {
				deleted[target] = info.ModTime()
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		return found[i].acceptedAt.Before(found[j].acceptedAt)
	})
	var replies []map[string]any
	seen := map[string]bool{}
	for _, record := range found {
		id := biliCommentID(record.row, "rpid")
		if seen[id] || !record.acceptedAt.After(deleted[id]) || !record.acceptedAt.After(deleted[root]) {
			continue
		}
		seen[id] = true
		replies = append(replies, biliMap(biliWire(record.row)))
	}
	return replies
}
