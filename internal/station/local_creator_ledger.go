package station

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/workspacefs"
)

const creatorRoundWindow = 30 * time.Minute

type creatorAutomationSettings struct {
	Keywords     string `json:"keywords"`
	Likes        bool   `json:"likes"`
	Replies      bool   `json:"replies"`
	Revision     int64  `json:"revision"`
	LikeSince    int64  `json:"-"`
	DanmakuLikes bool   `json:"danmaku_likes"`
	DanmakuSince int64  `json:"-"`
	ReplySince   int64  `json:"-"`
}

type creatorComment struct {
	Work       string           `json:"work_id"`
	ID         string           `json:"id"`
	Root       string           `json:"root,omitempty"`
	Text       string           `json:"text"`
	Author     string           `json:"author"`
	Time       int64            `json:"time"`
	Seen       int64            `json:"seen"`
	Like       string           `json:"like"`
	Reply      string           `json:"reply"`
	Draft      string           `json:"draft,omitempty"`
	Mentions   []creatorMention `json:"-"`
	Images     []string         `json:"-"`
	ImagePaths []string         `json:"image_urls,omitempty"`
	Operation  string           `json:"-"`
	Danmaku    bool             `json:"danmaku,omitempty"`
	CanLike    bool             `json:"-"`
	CanReply   bool             `json:"-"`
	LikeAfter  int64            `json:"-"`
	ReplyAfter int64            `json:"-"`
}

type creatorRound struct {
	ID       string           `json:"id"`
	Work     string           `json:"work_id"`
	Start    int64            `json:"start"`
	Due      int64            `json:"due"`
	Manual   bool             `json:"manual"`
	State    string           `json:"state"`
	Reason   string           `json:"reason,omitempty"`
	Attempts int              `json:"-"`
	Comments []creatorComment `json:"comments"`
}

const creatorRoundMaxAttempts = 5

const creatorLedgerSchema = `
CREATE TABLE IF NOT EXISTS creator_browse(
 scope TEXT NOT NULL, kind TEXT NOT NULL, work TEXT NOT NULL, page TEXT NOT NULL, payload BLOB NOT NULL, checked INTEGER NOT NULL,
 PRIMARY KEY(scope,kind,work,page)
);
CREATE TABLE IF NOT EXISTS settings(
 scope TEXT PRIMARY KEY, likes BOOLEAN NOT NULL, replies BOOLEAN NOT NULL, revision INTEGER NOT NULL, like_since INTEGER NOT NULL, reply_since INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS creator_keyword_filter(
 scope TEXT PRIMARY KEY, keywords TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS bili_danmaku_settings(
 scope TEXT PRIMARY KEY, enabled BOOLEAN NOT NULL, since INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS bili_danmaku_batch(
 scope TEXT PRIMARY KEY, data TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS bili_danmaku_batch_target(
 scope TEXT NOT NULL, batch TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL, already BOOLEAN NOT NULL,
 PRIMARY KEY(scope,batch,work,id)
);
CREATE TABLE IF NOT EXISTS round(
 id TEXT PRIMARY KEY, scope TEXT NOT NULL, work TEXT NOT NULL, start INTEGER NOT NULL, due INTEGER NOT NULL,
 manual BOOLEAN NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', next INTEGER NOT NULL DEFAULT 0, attempts INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS creator_round_work ON round(scope,work,start);
CREATE INDEX IF NOT EXISTS creator_round_due ON round(scope,state,due,next);
CREATE TABLE IF NOT EXISTS event(
 scope TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL, root TEXT NOT NULL, text TEXT NOT NULL, author TEXT NOT NULL,
 time INTEGER NOT NULL, seen INTEGER NOT NULL, round TEXT NOT NULL, like_state TEXT NOT NULL, reply_state TEXT NOT NULL,
 draft TEXT NOT NULL DEFAULT '', operation TEXT NOT NULL DEFAULT '', can_like BOOLEAN NOT NULL, can_reply BOOLEAN NOT NULL,
 PRIMARY KEY(scope,work,id)
);
CREATE INDEX IF NOT EXISTS creator_event_round ON event(round,seen,id);
CREATE INDEX IF NOT EXISTS creator_event_target ON event(scope,work,root);
CREATE TABLE IF NOT EXISTS manual_action_delay(
 scope TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL, like_after INTEGER NOT NULL, reply_after INTEGER NOT NULL,
 PRIMARY KEY(scope,work,id)
);
CREATE TABLE IF NOT EXISTS bili_comment_media(
 scope TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL, images TEXT NOT NULL,
 PRIMARY KEY(scope,work,id)
);
CREATE TABLE IF NOT EXISTS douyin_review_target(
 scope TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL, thread_root TEXT NOT NULL,
 PRIMARY KEY(scope,work,id)
);
CREATE TABLE IF NOT EXISTS bili_comment_mentions(
 scope TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL, mentions TEXT NOT NULL,
 PRIMARY KEY(scope,work,id)
);
CREATE TABLE IF NOT EXISTS bili_cleanup_config(
 scope TEXT PRIMARY KEY, enabled BOOLEAN NOT NULL, since INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS bili_cleanup_target(
 scope TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL, uid TEXT NOT NULL, state TEXT NOT NULL,
 PRIMARY KEY(scope,work,id)
);
CREATE TABLE IF NOT EXISTS bili_cleanup_log(
 scope TEXT NOT NULL, uid TEXT NOT NULL, name TEXT NOT NULL, sent_at INTEGER NOT NULL, deleted_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS bili_cleanup_log_scope ON bili_cleanup_log(scope,deleted_at);
CREATE TABLE IF NOT EXISTS bili_human_action(
 scope TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL, root TEXT NOT NULL,
 kind TEXT NOT NULL, state TEXT NOT NULL, reply_text TEXT NOT NULL,
 PRIMARY KEY(scope,work,id,root,kind)
);
CREATE TABLE IF NOT EXISTS creator_model_usage(
 scope TEXT NOT NULL, day TEXT NOT NULL, work TEXT NOT NULL, category TEXT NOT NULL,
 requests INTEGER NOT NULL, reported INTEGER NOT NULL, input INTEGER NOT NULL, output INTEGER NOT NULL,
 cache_hit INTEGER NOT NULL, cache_reported INTEGER NOT NULL,
 cost_cny REAL NOT NULL, cost_usd REAL NOT NULL, priced_cny INTEGER NOT NULL, priced_usd INTEGER NOT NULL,
 PRIMARY KEY(scope,day,work,category)
);
CREATE INDEX IF NOT EXISTS creator_model_usage_work ON creator_model_usage(scope,work,day);
CREATE TABLE IF NOT EXISTS work_stage(
 round TEXT NOT NULL, work TEXT NOT NULL, day TEXT NOT NULL, content TEXT NOT NULL, updated INTEGER NOT NULL,
 PRIMARY KEY(round,work,day)
);
`

func openCreatorLedger(ctx context.Context, dataDir string) (*sql.DB, error) {
	dir := filepath.Join(stationApplicationsDir(dataDir), "creator-workbench")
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
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL;"+creatorLedgerSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := retireBiliAutomaticCleanup(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

type creatorSettingsReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readCreatorSettings(ctx context.Context, db creatorSettingsReader, scope string) (creatorAutomationSettings, error) {
	var value creatorAutomationSettings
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

const creatorKeywordMatchSQL = `EXISTS(SELECT 1 FROM creator_keyword_filter f, json_each(f.keywords) k
 WHERE f.scope=e.scope AND k.value<>'' AND instr(e.text,k.value)>0)`

func saveCreatorSettings(ctx context.Context, db *sql.DB, scope string, next creatorAutomationSettings, now time.Time, keywords ...string) (creatorAutomationSettings, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return next, err
	}
	defer tx.Rollback()
	old, err := readCreatorSettings(ctx, tx, scope)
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
 WHERE scope=? AND id NOT LIKE 'dm:%' AND operation='' AND (like_state='queued' OR reply_state IN ('queued','review')) AND `+creatorKeywordMatchSQL, scope); err != nil {
			return next, err
		}
	}
	return next, tx.Commit()
}

func collectCreatorComments(ctx context.Context, db *sql.DB, scope string, events []creatorComment, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveCollectedCreatorComments(ctx, tx, scope, events, now); err != nil {
		return err
	}
	return tx.Commit()
}

func saveCollectedCreatorComments(ctx context.Context, tx *sql.Tx, scope string, events []creatorComment, now time.Time) error {
	setting, err := readCreatorSettings(ctx, tx, scope)
	if err != nil {
		return err
	}
	keywords := strings.Fields(setting.Keywords)
	for _, event := range events {
		if event.ID == "" || event.Work == "" {
			continue
		}
		if !event.Danmaku && validCreatorWorkID("bilibili", event.Work) {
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
		if validLocalDouyinCommentID(event.Work) && event.Root != "" {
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
			round = localCheckpointKey("creator-window-v1", scope, event.Work, event.ID)
			_, err = tx.ExecContext(ctx, "INSERT INTO round(id,scope,work,start,due,manual,state) VALUES(?,?,?,?,?,0,'pending')",
				round, scope, event.Work, seen, seen+int64(creatorRoundWindow/time.Second))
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
		if !event.Danmaku && validCreatorWorkID("bilibili", event.Work) {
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

func listCreatorRounds(ctx context.Context, db *sql.DB, scope string, day time.Time, before int64) ([]creatorRound, error) {
	if err := settleCreatorRounds(ctx, db, scope, time.Now()); err != nil {
		return nil, err
	}
	const fields = "id,work,start,due,manual,state,reason,attempts"
	rows, err := db.QueryContext(ctx, "SELECT "+fields+" FROM round WHERE scope=? AND state<>'hidden' AND start>=? AND start<? AND (?=0 OR start<?) ORDER BY start DESC,id LIMIT 200",
		scope, day.Unix(), day.AddDate(0, 0, 1).Unix(), before, before)
	if err != nil {
		return nil, err
	}
	result, err := readCreatorRoundRows(rows)
	if err != nil {
		return nil, err
	}
	for i := range result {
		if err := creatorRoundComments(ctx, db, scope, &result[i]); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func settleCreatorRounds(ctx context.Context, db *sql.DB, scope string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE event SET
like_state=CASE WHEN like_state='queued' THEN 'failed' ELSE like_state END,
reply_state=CASE WHEN reply_state='queued' THEN CASE WHEN operation='' THEN 'failed' ELSE 'uncertain' END ELSE reply_state END
WHERE scope=? AND round IN (SELECT id FROM round WHERE scope=? AND state IN ('pending','running') AND attempts>=?)`, scope, scope, creatorRoundMaxAttempts); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE round SET state='completed',next=0,reason=CASE
WHEN attempts>=? THEN '自动处理已停止：' || COALESCE(NULLIF(reason,''),'重试次数已用完')
WHEN EXISTS(SELECT 1 FROM event WHERE event.round=round.id AND (like_state='uncertain' OR reply_state='uncertain')) THEN '已停止自动处理，平台回执未确认'
WHEN EXISTS(SELECT 1 FROM event WHERE event.round=round.id AND (like_state='failed' OR reply_state='failed')) THEN '部分互动失败'
ELSE '' END
WHERE scope=? AND state IN ('pending','running') AND (attempts>=? OR
 (due<=? AND NOT EXISTS(SELECT 1 FROM event WHERE event.round=round.id AND (like_state='queued' OR reply_state='queued'))))`,
		creatorRoundMaxAttempts, scope, creatorRoundMaxAttempts, now.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func validCreatorRoundID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 64 && err == nil
}

func changeCreatorRoundState(ctx context.Context, db *sql.DB, scope, id, action string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if action == "round-hide" {
		result, err := tx.ExecContext(ctx, "UPDATE round SET state='hidden' WHERE scope=? AND id=? AND state IN ('completed','cancelled','hidden')", scope, id)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return errors.New("请先取消仍在执行的回合")
		}
		return tx.Commit()
	}
	result, err := tx.ExecContext(ctx, "UPDATE round SET state='cancelled',reason='已取消未提交的互动',next=0 WHERE scope=? AND id=? AND state IN ('pending','running','cancelled')", scope, id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errors.New("回合已结束或不存在，请刷新")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE event SET
like_state=CASE WHEN like_state='queued' THEN 'cancelled' ELSE like_state END,
reply_state=CASE WHEN reply_state='queued' THEN 'cancelled' ELSE reply_state END
WHERE scope=? AND round=?`, scope, id); err != nil {
		return err
	}
	return tx.Commit()
}

func markBiliRoundTargetUnavailable(ctx context.Context, db *sql.DB, scope string, event creatorComment) error {
	_, err := db.ExecContext(ctx, `UPDATE event SET
like_state=CASE WHEN like_state IN ('queued','failed') THEN 'unavailable' ELSE like_state END,
reply_state=CASE WHEN reply_state IN ('queued','review','off','failed') THEN 'unavailable' ELSE reply_state END,
draft=CASE WHEN reply_state IN ('queued','review','off','failed') THEN '' ELSE draft END
WHERE scope=? AND work=? AND id=? AND operation=''`, scope, event.Work, event.ID)
	return err
}

func readCreatorRoundRows(rows *sql.Rows) ([]creatorRound, error) {
	defer rows.Close()
	result := []creatorRound{}
	for rows.Next() {
		var row creatorRound
		if err := rows.Scan(&row.ID, &row.Work, &row.Start, &row.Due, &row.Manual, &row.State, &row.Reason, &row.Attempts); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func creatorRoundComments(ctx context.Context, db *sql.DB, scope string, result *creatorRound) error {
	rows, err := db.QueryContext(ctx, `SELECT e.work,e.id,e.root,e.text,e.author,e.time,e.seen,e.like_state,e.reply_state,e.draft,e.operation,e.can_like,e.can_reply,
 COALESCE(d.like_after,0),COALESCE(d.reply_after,0),COALESCE(m.images,''),COALESCE(n.mentions,'') FROM event e
 LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
 LEFT JOIN bili_comment_media m ON m.scope=e.scope AND m.work=e.work AND m.id=e.id
 LEFT JOIN bili_comment_mentions n ON n.scope=e.scope AND n.work=e.work AND n.id=e.id
 WHERE e.scope=? AND e.round=? ORDER BY e.seen,e.id`, scope, result.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	result.Comments = []creatorComment{}
	for rows.Next() {
		var event creatorComment
		var images, mentions string
		if err := rows.Scan(&event.Work, &event.ID, &event.Root, &event.Text, &event.Author, &event.Time, &event.Seen,
			&event.Like, &event.Reply, &event.Draft, &event.Operation, &event.CanLike, &event.CanReply, &event.LikeAfter, &event.ReplyAfter, &images, &mentions); err != nil {
			return err
		}
		if images != "" {
			_ = json.Unmarshal([]byte(images), &event.Images)
		}
		if mentions != "" {
			_ = json.Unmarshal([]byte(mentions), &event.Mentions)
		}
		_, _, event.Danmaku = biliDanmakuTarget(event.ID)
		result.Comments = append(result.Comments, event)
	}
	return rows.Err()
}

func dueCreatorRound(ctx context.Context, db *sql.DB, scope string, setting creatorAutomationSettings, now time.Time) (*creatorRound, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.id,r.work,r.start,r.due,r.manual,r.state,r.reason,r.attempts FROM round r
WHERE r.scope=? AND r.state IN ('running','pending') AND r.start<=? AND r.next<=? AND r.attempts<?
AND EXISTS(SELECT 1 FROM event e LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
 WHERE e.round=r.id AND ((e.like_state='queued' AND ((r.manual AND COALESCE(d.like_after,0)=0) OR ((CASE WHEN e.id LIKE 'dm:%' THEN ? ELSE ? END) AND COALESCE(d.like_after,0)<=?)))
 OR (e.reply_state='queued' AND (e.operation<>'' OR (r.manual AND COALESCE(d.reply_after,0)=0) OR (? AND COALESCE(d.reply_after,0)<=?)))))
ORDER BY r.manual DESC,r.due,r.id LIMIT 1`, scope, now.Unix(), now.Unix(), creatorRoundMaxAttempts, setting.DanmakuLikes, setting.Likes, now.Unix(), setting.Replies, now.Unix())
	if err != nil {
		return nil, err
	}
	list, err := readCreatorRoundRows(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	row := &list[0]
	return row, creatorRoundComments(ctx, db, scope, row)
}

func queueCreatorManualRound(ctx context.Context, db *sql.DB, scope, work string, likes, replies bool, now time.Time, closedWorks ...string) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id := localCheckpointKey("creator-manual-v1", scope, work, now.UnixNano())
	closed, _ := json.Marshal(append([]string{}, closedWorks...))
	const eligible = `e.scope=? AND e.id NOT LIKE 'dm:%' AND (?='' OR e.work=?) AND e.operation='' AND r.state<>'running'
 AND e.work NOT IN (SELECT value FROM json_each(?))
 AND NOT ` + creatorKeywordMatchSQL + `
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

func skipCreatorComment(ctx context.Context, db *sql.DB, scope string, event creatorComment) error {
	_, err := db.ExecContext(ctx, "UPDATE event SET like_state=CASE WHEN like_state='queued' THEN 'skipped' ELSE like_state END,reply_state=CASE WHEN reply_state='queued' THEN 'skipped' ELSE reply_state END WHERE scope=? AND work=? AND id=?",
		scope, event.Work, event.ID)
	return err
}

func saveCreatorOutcome(ctx context.Context, db *sql.DB, scope string, event creatorComment, field, state string) error {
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
