package creatorledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type SettingsReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func ReadSettings(ctx context.Context, db SettingsReader, scope string) (Settings, error) {
	var value Settings
	var encoded string
	err := db.QueryRowContext(ctx, `SELECT COALESCE(s.likes,0),COALESCE(s.replies,0),COALESCE(s.revision,0),
 COALESCE(s.like_since,0),COALESCE(s.reply_since,0),COALESCE(f.keywords,'[]'),COALESCE(dm.enabled,0),COALESCE(dm.since,0)
 FROM (SELECT ? AS scope) AS a LEFT JOIN settings s ON s.scope=a.scope
 LEFT JOIN creator_keyword_filter f ON f.scope=a.scope LEFT JOIN bili_danmaku_settings dm ON dm.scope=a.scope`, scope).
		Scan(&value.Likes, &value.Replies, &value.Revision, &value.LikeSince, &value.ReplySince, &encoded, &value.DanmakuLikes, &value.DanmakuSince)
	if err == nil {
		var words []string
		err = json.Unmarshal([]byte(encoded), &words)
		value.Keywords = strings.Join(words, " ")
	}
	return value, err
}

const KeywordMatchSQL = `EXISTS(SELECT 1 FROM creator_keyword_filter f, json_each(f.keywords) k
 WHERE f.scope=e.scope AND k.value<>'' AND instr(e.text,k.value)>0)`

func SaveSettings(ctx context.Context, db *sql.DB, scope string, next Settings, now time.Time, keywords ...string) (Settings, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return next, err
	}
	defer tx.Rollback()
	old, err := ReadSettings(ctx, tx, scope)
	if err != nil {
		return next, err
	}
	if old.Revision != next.Revision {
		return next, errors.New("互动设置已变化，请刷新")
	}
	next.Revision++
	next.LikeSince, next.ReplySince = old.LikeSince, old.ReplySince
	next.DanmakuLikes, next.DanmakuSince = old.DanmakuLikes, old.DanmakuSince
	if !old.Likes && next.Likes {
		next.LikeSince = now.Unix()
	}
	if !old.Replies && next.Replies {
		next.ReplySince = now.Unix()
	}
	if old.Likes && !next.Likes || old.Replies && !next.Replies {
		// Keep explicitly requested actions and submitted jobs. A new grant
		// starts a new automatic epoch instead of replaying unsent old comments.
		_, err = tx.ExecContext(ctx, `UPDATE event AS e SET
like_state=CASE WHEN ? AND like_state='queued' AND EXISTS(SELECT 1 FROM round r LEFT JOIN manual_action_delay d
ON d.scope=e.scope AND d.work=e.work AND d.id=e.id WHERE r.id=e.round AND (r.manual=0 OR COALESCE(d.like_after,0)>0)) THEN 'off' ELSE like_state END,
reply_state=CASE WHEN ? AND reply_state='queued' AND operation='' AND EXISTS(SELECT 1 FROM round r LEFT JOIN manual_action_delay d
ON d.scope=e.scope AND d.work=e.work AND d.id=e.id WHERE r.id=e.round AND (r.manual=0 OR COALESCE(d.reply_after,0)>0)) THEN 'off' ELSE reply_state END
WHERE scope=? AND id NOT LIKE 'dm:%' AND (like_state='queued' OR reply_state='queued')`, old.Likes && !next.Likes, old.Replies && !next.Replies, scope)
		if err != nil {
			return next, err
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO settings(scope,likes,replies,revision,like_since,reply_since) VALUES(?,?,?,?,?,?) ON CONFLICT(scope) DO UPDATE SET likes=excluded.likes,replies=excluded.replies,revision=excluded.revision,like_since=excluded.like_since,reply_since=excluded.reply_since", scope, next.Likes, next.Replies, next.Revision, next.LikeSince, next.ReplySince)
	if err != nil {
		return next, err
	}
	next.Keywords = old.Keywords
	if len(keywords) != 0 {
		words := strings.Fields(keywords[0])
		next.Keywords = strings.Join(words, " ")
		encoded, _ := json.Marshal(words)
		if _, err := tx.ExecContext(ctx, `INSERT INTO creator_keyword_filter(scope,keywords) VALUES(?,?)
 ON CONFLICT(scope) DO UPDATE SET keywords=excluded.keywords`, scope, string(encoded)); err != nil {
			return next, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE event AS e SET
 like_state=CASE WHEN like_state='queued' THEN 'filtered' ELSE like_state END,
 reply_state=CASE WHEN reply_state IN ('queued','review') THEN 'filtered' ELSE reply_state END,
 draft=CASE WHEN reply_state IN ('queued','review') THEN '' ELSE draft END
 WHERE scope=? AND id NOT LIKE 'dm:%' AND operation='' AND (like_state='queued' OR reply_state IN ('queued','review')) AND `+KeywordMatchSQL, scope); err != nil {
			return next, err
		}
	}
	return next, tx.Commit()
}

func ActionEnabled(manual bool, after int64, enabled bool, now time.Time) bool {
	return manual && after == 0 || enabled && after <= now.Unix()
}
