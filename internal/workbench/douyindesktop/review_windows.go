package douyindesktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"wechat-bot/internal/workbench/reviewdata"
)

// Include only locally reachable comments. The desktop never submits an
// identity supplied by a model, nor opens a browser during drafting.
func (l *Library) Review(ctx context.Context, owner, revision, id string) (reviewdata.ReviewSet, error) {
	return l.collectReview(ctx, owner, revision, id, nil)
}

func (l *Library) LikeReview(ctx context.Context, owner, revision, id string) (reviewdata.ReviewSet, map[string]int, error) {
	skipped := map[string]int{}
	set, err := l.collectReview(ctx, owner, revision, id, skipped)
	return set, skipped, err
}

func (l *Library) collectReview(ctx context.Context, owner, revision, id string, skipped map[string]int) (reviewdata.ReviewSet, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var set reviewdata.ReviewSet
	active, err := l.active()
	if err != nil || active != owner || l.session.Revision != revision || skipped != nil && !l.session.Likes || !numeric.MatchString(id) {
		return set, errSession
	}
	var c catalog
	if err = l.read(cacheName(owner), &c); err != nil {
		return set, err
	}
	for _, w := range c.Works {
		if w.ID == id && w.Kind != "unknown" {
			set.Title = w.Title
			set.Targets = map[string]reviewdata.ReviewTarget{}
			break
		}
	}
	if set.Targets == nil {
		return set, errTarget
	}
	_, book, err := l.interactions(id)
	if err != nil {
		return set, err
	}
	seen := map[string]bool{}
	var collect func(string, string) error
	collect = func(root, rootText string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var t thread
		if e := l.read(l.threadName(id, root), &t); e != nil {
			return e
		}
		if root == "" && len(t.Pages) == 0 {
			return errors.New("请先同步这件作品的评论")
		}
		for key, n := "", 0; n < len(t.Pages); n++ {
			page, ok := t.Pages[key]
			if !ok {
				break
			}
			for _, row := range page.Items {
				if seen[row.ID] || !numeric.MatchString(row.ID) {
					return errPage
				}
				seen[row.ID] = true
				parent := root
				if parent == "" {
					parent = row.ID
				}
				record := book[row.ID]
				receipt := record.Current
				reason := ""
				if skipped != nil {
					switch {
					case page.Ownership[row.ID] == "self":
						reason = "self"
					case page.Ownership[row.ID] != "other":
						reason = "unknown"
					case receipt.Like == "uncertain":
						reason = "pending"
					case record.ManualUnlike || receipt.Like == "unliked" && !record.CheckedOnly:
						reason = "manual"
					case receipt.Like == "liked" || page.Liked[row.ID]:
						reason = "liked"
					}
				}
				if row.Proof == "" || page.Authors[row.ID] == "" || strings.TrimSpace(row.Text) == "" {
					set.Unknown++
					if skipped != nil {
						skipped["unknown"]++
					}
				} else if reason != "" {
					skipped[reason]++
				} else if skipped != nil || receipt.Reply == "" {
					target := reviewdata.ReviewTarget{ID: row.ID, Root: parent, Author: row.Author, Text: row.Text, RootText: rootText, Identity: row.Proof, Keys: receipt.Version}
					if skipped != nil {
						target.Observation = receipt.Version
					}
					set.Items = append(set.Items, target)
					set.Targets[row.ID] = target
				}
				if root == "" && row.HasReplies {
					if e := collect(row.ID, row.Text); e != nil {
						return e
					}
				}
			}
			if page.Complete || page.Next == "" {
				break
			}
			key = page.Next
		}
		return nil
	}
	if err = collect("", ""); err != nil {
		return set, err
	}
	raw, _ := json.Marshal([]any{owner, id, set.Title, set.Items, set.Unknown})
	set.Snapshot = fmt.Sprintf("%x", sha256.Sum256(raw))
	return set, nil
}
func (l *Library) ReviewCurrent(ctx context.Context, owner, revision, id string, previous reviewdata.ReviewSet) bool {
	set, err := l.Review(ctx, owner, revision, id)
	return err == nil && set.Snapshot == previous.Snapshot
}

// Route an approved row through the same durable submit guard as single replies.
func (l *Library) SubmitReviewed(ctx context.Context, owner, login, work string, t reviewdata.ReviewTarget, draft string, before func(context.Context) error) (string, string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.session.Account != owner {
		return "", "", errSession
	}
	result, err := l.handle(ctx, request{Action: "reply", Revision: login, Work: work, Comment: t.ID, Root: t.Root, Proof: t.Identity, Version: t.Keys, Draft: draft, Confirm: true, beforeReview: before})
	if err != nil {
		return "", "", err
	}
	r := result.(interactionReceipt)
	return r.Reply, r.ReplyID, nil
}
func (l *Library) CanReply(owner, login string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	active, e := l.active()
	return e == nil && owner == active && l.session.Revision == login && l.session.Replies
}

var errAlreadyLiked = errors.New("页面已点赞")

func (l *Library) CanLike(owner, login string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	active, e := l.active()
	return e == nil && owner == active && l.session.Revision == login && l.session.Likes
}

func (l *Library) SubmitReviewedLike(ctx context.Context, owner, login, work string, t reviewdata.ReviewTarget, before func(context.Context) error) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.session.Account != owner || before == nil {
		return "", errSession
	}
	result, err := l.handle(ctx, request{Action: "like", Revision: login, Work: work, Comment: t.ID, Root: t.Root, Proof: t.Identity, Version: t.Keys, Confirm: true, beforeReview: before})
	switch err {
	case errAlreadyLiked:
		return "already", nil
	case errSkipped:
		return "skipped", nil
	case nil:
		return result.(interactionReceipt).Like, nil
	default:
		return "", err
	}
}
