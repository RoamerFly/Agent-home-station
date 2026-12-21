package creatorledger

import (
	"time"
	"wechat-bot/internal/workbench/browsecache"
)

type Mention struct {
	Name         string `json:"name"`
	AccountID    string `json:"account_id,omitempty"`
	AccountOwner bool   `json:"account_owner"`
}

const Window = 30 * time.Minute

type Settings struct {
	Keywords     string `json:"keywords"`
	Likes        bool   `json:"likes"`
	Replies      bool   `json:"replies"`
	Revision     int64  `json:"revision"`
	LikeSince    int64  `json:"-"`
	DanmakuLikes bool   `json:"danmaku_likes"`
	DanmakuSince int64  `json:"-"`
	ReplySince   int64  `json:"-"`
}

type Comment struct {
	Work       string    `json:"work_id"`
	ID         string    `json:"id"`
	Root       string    `json:"root,omitempty"`
	Text       string    `json:"text"`
	Author     string    `json:"author"`
	Time       int64     `json:"time"`
	Seen       int64     `json:"seen"`
	Like       string    `json:"like"`
	Reply      string    `json:"reply"`
	Draft      string    `json:"draft,omitempty"`
	Mentions   []Mention `json:"-"`
	Images     []string  `json:"-"`
	ImagePaths []string  `json:"image_urls,omitempty"`
	Operation  string    `json:"-"`
	Danmaku    bool      `json:"danmaku,omitempty"`
	CanLike    bool      `json:"-"`
	CanReply   bool      `json:"-"`
	LikeAfter  int64     `json:"-"`
	ReplyAfter int64     `json:"-"`
}

type Round struct {
	ID       string    `json:"id"`
	Work     string    `json:"work_id"`
	Start    int64     `json:"start"`
	Due      int64     `json:"due"`
	Manual   bool      `json:"manual"`
	State    string    `json:"state"`
	Reason   string    `json:"reason,omitempty"`
	Attempts int       `json:"attempts,omitempty"`
	Next     int64     `json:"next,omitempty"`
	Comments []Comment `json:"comments"`
}

const MaxAttempts = 5

const Schema = browsecache.Schema + `CREATE TABLE IF NOT EXISTS settings(
 scope TEXT PRIMARY KEY, likes BOOLEAN NOT NULL, replies BOOLEAN NOT NULL, revision INTEGER NOT NULL, like_since INTEGER NOT NULL, reply_since INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS creator_keyword_filter(
 scope TEXT PRIMARY KEY, keywords TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS bili_danmaku_settings(
 scope TEXT PRIMARY KEY, enabled BOOLEAN NOT NULL, since INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS bili_comment_scan(
 scope TEXT PRIMARY KEY, revision INTEGER NOT NULL, page INTEGER NOT NULL, position INTEGER NOT NULL,
 next_work TEXT NOT NULL, updated INTEGER NOT NULL, incomplete BOOLEAN NOT NULL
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
CREATE TABLE IF NOT EXISTS bili_review_ignore(
 scope TEXT NOT NULL, work TEXT NOT NULL, id TEXT NOT NULL,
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
