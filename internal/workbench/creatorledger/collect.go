package creatorledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

var videoID = regexp.MustCompile("^BV[0-9A-Za-z]{10}$")
var numericID = regexp.MustCompile("^[1-9][0-9]{0,19}$")

// Preserve the station's historical job identity, including its JSON encoding.
func roundKey(values ...any) string {
	b, _ := json.Marshal(values)
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}

func Collect(ctx context.Context, db *sql.DB, scope string, events []Comment, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := CollectTx(ctx, tx, scope, events, now); err != nil {
		return err
	}
	return tx.Commit()
}

func CollectTx(ctx context.Context, tx *sql.Tx, scope string, events []Comment, now time.Time) error {
	setting, err := ReadSettings(ctx, tx, scope)
	if err != nil {
		return err
	}
	keywords := strings.Fields(setting.Keywords)
	for _, event := range events {
		if event.ID == "" || event.Work == "" {
			continue
		}
		if !event.Danmaku && videoID.MatchString(event.Work) {
			var deleted bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bili_human_action
 WHERE scope=? AND work=? AND root=? AND kind='delete' AND (id=? OR id=root))`,
				scope, event.Work, event.Root, event.ID).Scan(&deleted); err != nil {
				return err
			}
			if deleted {
				continue
			}
			if len(event.Mentions) > 0 {
				mentions, _ := json.Marshal(event.Mentions)
				if _, err := tx.ExecContext(ctx, `INSERT INTO bili_comment_mentions(scope,work,id,mentions) VALUES(?,?,?,?)
 ON CONFLICT(scope,work,id) DO UPDATE SET mentions=excluded.mentions WHERE mentions<>excluded.mentions`, scope, event.Work, event.ID, string(mentions)); err != nil {
					return err
				}
			}
			if len(event.Images) > 0 {
				images, _ := json.Marshal(event.Images)
				if _, err := tx.ExecContext(ctx, `INSERT INTO bili_comment_media(scope,work,id,images) VALUES(?,?,?,?)
 ON CONFLICT(scope,work,id) DO UPDATE SET images=excluded.images WHERE images<>excluded.images`, scope, event.Work, event.ID, string(images)); err != nil {
					return err
				}
			}
		}
		// Douyin uses a notification ID for the job and the platform comment ID
		// in Root. A duplicate notification must not spawn a second job.
		if numericID.MatchString(event.Work) && event.Root != "" {
			if _, err := tx.ExecContext(ctx, "UPDATE event SET root=? WHERE scope=? AND work=? AND id=? AND root=''", event.Root, scope, event.Work, event.ID); err != nil {
				return err
			}
			var canonical string
			err := tx.QueryRowContext(ctx, `SELECT id FROM event WHERE scope=? AND work=? AND root=?
ORDER BY CASE WHEN operation<>'' OR reply_state IN ('accepted','uncertain') THEN 0 ELSE 1 END,seen,id LIMIT 1`,
				scope, event.Work, event.Root).Scan(&canonical)
			if err == nil && canonical != event.ID {
				continue
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		var existing string
		err := tx.QueryRowContext(ctx, "SELECT id FROM event WHERE scope=? AND work=? AND id=?", scope, event.Work, event.ID).Scan(&existing)
		if err == nil {
			if event.Like == "accepted" || event.Reply == "accepted" {
				_, err = tx.ExecContext(ctx, "UPDATE event SET like_state=CASE WHEN ? AND like_state<>'manual_unliked' THEN 'accepted' ELSE like_state END,draft=CASE WHEN ? AND reply_state<>'accepted' AND substr(work,1,2)='BV' THEN '' ELSE draft END,reply_state=CASE WHEN ? THEN 'accepted' ELSE reply_state END WHERE scope=? AND work=? AND id=?",
					event.Like == "accepted", event.Reply == "accepted", event.Reply == "accepted", scope, event.Work, event.ID)
				if err != nil {
					return err
				}
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		seen := event.Seen
		if seen == 0 {
			seen = now.Unix()
		}
		var round string
		err = tx.QueryRowContext(ctx, "SELECT id FROM round WHERE scope=? AND work=? AND manual=0 AND start<=? AND due>? AND state IN ('pending','running') ORDER BY start DESC LIMIT 1", scope, event.Work, seen, seen).Scan(&round)
		if errors.Is(err, sql.ErrNoRows) {
			round = roundKey("creator-window-v1", scope, event.Work, event.ID)
			_, err = tx.ExecContext(ctx, "INSERT INTO round(id,scope,work,start,due,manual,state) VALUES(?,?,?,?,?,0,'pending')",
				round, scope, event.Work, seen, seen+int64(Window/time.Second))
		}
		if err != nil {
			return err
		}
		like, reply := "off", "off"
		likes, since := setting.Likes, setting.LikeSince
		if event.Danmaku {
			likes, since = setting.DanmakuLikes, setting.DanmakuSince
		}
		if event.CanLike && likes && since > 0 && event.Time >= since {
			like = "queued"
		}
		if event.CanReply && setting.Replies && setting.ReplySince > 0 && event.Time >= setting.ReplySince {
			reply = "queued"
		}
		for _, keyword := range keywords {
			if !event.Danmaku && strings.Contains(event.Text, keyword) {
				like, reply = "filtered", "filtered"
				break
			}
		}
		if event.Like == "accepted" {
			like = "accepted"
		}
		if event.Reply == "accepted" {
			reply = "accepted"
		}
		draft := ""
		if !event.Danmaku && videoID.MatchString(event.Work) {
			err := tx.QueryRowContext(ctx, `SELECT
 COALESCE(MAX(CASE WHEN kind='like' THEN state END),?),
 COALESCE(MAX(CASE WHEN kind='reply' THEN state END),?),
 COALESCE(MAX(CASE WHEN kind='reply' THEN reply_text END),'')
 FROM bili_human_action WHERE scope=? AND work=? AND id=? AND root=?`,
				like, reply, scope, event.Work, event.ID, event.Root).Scan(&like, &reply, &draft)
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO event(scope,work,id,root,text,author,time,seen,round,like_state,reply_state,draft,can_like,can_reply) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			scope, event.Work, event.ID, event.Root, event.Text, event.Author, event.Time, seen, round, like, reply, draft, event.CanLike, event.CanReply)
		if err != nil {
			return err
		}
	}
	return nil
}

func QueueManual(ctx context.Context, db *sql.DB, scope, work string, likes, replies bool, now time.Time, closedWorks ...string) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id := roundKey("creator-manual-v1", scope, work, now.UnixNano())
	closed, _ := json.Marshal(append([]string{}, closedWorks...))
	const eligible = `e.scope=? AND e.id NOT LIKE 'dm:%' AND (?='' OR e.work=?) AND e.operation='' AND r.state<>'running'
 AND e.work NOT IN (SELECT value FROM json_each(?))
 AND NOT ` + KeywordMatchSQL + `
 AND NOT (substr(e.work,1,2)='BV' AND r.manual AND e.reply_state='queued')
 AND ((? AND e.can_like AND e.like_state IN ('off','queued','failed','comments_closed','filtered') AND e.reply_state<>'accepted') OR (? AND e.can_reply AND e.reply_state IN ('off','queued','failed','comments_closed','filtered')))`
	// Moving a comment into a manual round must not expedite the other
	// pre-existing automatic action. Retain its original retry time.
	_, err = tx.ExecContext(ctx, `INSERT INTO manual_action_delay(scope,work,id,like_after,reply_after)
 SELECT e.scope,e.work,e.id,
 CASE WHEN NOT ? AND e.like_state='queued' THEN CASE WHEN r.manual THEN COALESCE(d.like_after,0) ELSE MAX(r.start,r.next) END ELSE 0 END,
 CASE WHEN NOT ? AND e.reply_state='queued' THEN CASE WHEN r.manual THEN COALESCE(d.reply_after,0) ELSE MAX(r.start,r.next) END ELSE 0 END
 FROM event e JOIN round r ON r.id=e.round LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
 WHERE `+eligible+` ON CONFLICT(scope,work,id) DO UPDATE SET like_after=excluded.like_after,reply_after=excluded.reply_after`,
		likes, replies, scope, work, work, string(closed), likes, replies)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE event SET round=?,like_state=CASE WHEN ? AND can_like AND like_state IN ('off','failed','comments_closed','filtered') THEN 'queued' ELSE like_state END,
 reply_state=CASE WHEN ? AND can_reply AND reply_state IN ('off','failed','comments_closed','filtered') THEN 'queued' ELSE reply_state END
 WHERE (scope,work,id) IN (SELECT e.scope,e.work,e.id FROM event e JOIN round r ON r.id=e.round WHERE `+eligible+`)`,
		id, likes, replies, scope, work, work, string(closed), likes, replies)
	if err != nil {
		return 0, err
	}
	count, err := res.RowsAffected()
	if err != nil || count == 0 {
		return count, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO round(id,scope,work,start,due,manual,state) VALUES(?,?,?,?,?,1,'pending')", id, scope, work, now.Unix(), now.Unix()); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM round WHERE scope=? AND NOT EXISTS (SELECT 1 FROM event WHERE event.round=round.id)", scope); err != nil {
		return 0, err
	}
	return count, tx.Commit()
}
