package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// Actions preserves the order in which works and comments entered the round.
// A recorded job can be inspected even if submitting new replies is disabled.
type Action struct {
	Event                 Comment
	Like, Reply, CheckJob bool
}
type WorkActions struct {
	Work  string
	Items []Action
}

func Actions(r Round, s Settings, now time.Time) []WorkActions {
	var groups []WorkActions
	indexes := map[string]int{}
	for _, event := range r.Comments {
		likes := s.Likes
		if event.Danmaku {
			likes = s.DanmakuLikes
		}
		item := Action{
			Event:    event,
			Like:     event.Like == "queued" && ActionEnabled(r.Manual, event.LikeAfter, likes, now),
			Reply:    event.Reply == "queued" && ActionEnabled(r.Manual, event.ReplyAfter, s.Replies, now),
			CheckJob: event.Reply == "queued" && event.Operation != "",
		}
		if !item.Like && !item.Reply && !item.CheckJob {
			continue
		}
		i, ok := indexes[event.Work]
		if !ok {
			i = len(groups)
			indexes[event.Work] = i
			groups = append(groups, WorkActions{Work: event.Work})
		}
		groups[i].Items = append(groups[i].Items, item)
	}
	return groups
}

// SharedReceipts is a read-only snapshot. The writer must still acquire the
// platform's per-account lock and recheck the receipt before submission.
type SharedReceipts func(work, id string) (like, reply string)

type BiliActions struct {
	Prior        SharedReceipts
	Paused       func() bool
	AllowReplies func(after int64) error
	Draft        func(ctx context.Context, work string, events []Comment) error
	Perform      func(Comment, string) error
}

var ErrWriteScheduled = errors.New("等待下次弹幕点赞")

// Process consumes known results before any generation or platform request.
// Another process may have already replied while this one was stopped.
func (ops BiliActions) Process(ctx context.Context, db *sql.DB, scope string, r Round, s Settings) error {
	groups := Actions(r, s, time.Now())
	var first error
	interrupted := func(err error) bool {
		if err == nil {
			return false
		}
		if first == nil {
			first = err
		}
		return ctx.Err() != nil || ops.Paused()
	}
	for _, g := range groups {
		for i := range g.Items {
			if err := ctx.Err(); err != nil {
				return err
			}
			item := &g.Items[i]
			e := item.Event
			if ops.Prior != nil {
				like, reply := ops.Prior(g.Work, e.ID)
				if item.Reply && reply != "" {
					if err := SettleSharedOutcome(ctx, db, scope, r.ID, e, "reply_state", reply); err != nil {
						return err
					}
					item.Reply = false
				}
				if item.Like && like != "" {
					if err := SettleSharedOutcome(ctx, db, scope, r.ID, e, "like_state", like); err != nil {
						return err
					}
					item.Like = false
				}
			}
			if item.Like {
				err := ops.Perform(e, "like_state")
				if errors.Is(err, ErrWriteScheduled) {
					return err
				}
				if interrupted(err) {
					return first
				}
			}
		}
	}
	for _, g := range groups {
		var pending []Comment
		for _, item := range g.Items {
			if !item.Reply {
				continue
			}
			queued, err := ActionQueued(ctx, db, scope, r.ID, item.Event, "reply_state")
			if err != nil {
				return err
			}
			if queued {
				pending = append(pending, item.Event)
			}
		}
		if len(pending) == 0 {
			continue
		}
		if err := ops.AllowReplies(pending[0].ReplyAfter); err != nil {
			if interrupted(err) {
				return first
			}
			continue
		}
		if slices.ContainsFunc(pending, func(e Comment) bool { return e.Draft == "" }) {
			if err := ops.Draft(ctx, g.Work, pending); err != nil {
				if interrupted(err) {
					return first
				}
				continue
			}
		}
		for _, e := range pending {
			if e.Draft != "" && interrupted(ops.Perform(e, "reply_state")) {
				return first
			}
		}
	}
	return first
}

// CheckAction rechecks live preferences immediately before a queued action.
func CheckAction(ctx context.Context, db *sql.DB, scope string, manual bool, field string, after int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if field != "like_state" && field != "reply_state" {
		return errors.New("未知的评论操作")
	}
	if manual && after == 0 {
		return nil
	}
	s, err := ReadSettings(ctx, db, scope)
	if err != nil {
		return err
	}
	if !ActionEnabled(manual, after, field == "like_state" && s.Likes || field == "reply_state" && s.Replies, time.Now()) {
		return errors.New("评论自动互动已关闭")
	}
	return nil
}
