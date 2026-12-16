package douyindesktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/reviewdata"
)

// Review data belongs to the desktop account, never to the cross-process
// submission ledger. It confers no authority to send, retry or settle a write.
type receiptReviews map[string]receiptReview
type receiptReview struct {
	Receipt                                     interactionReceipt
	Note, Checked, Observation, LikeObservation string
	Root, Cursor                                string
	Seen                                        int
}
type pendingDetail struct {
	reviewdata.PendingReceipt
	Version     string `json:"version"`
	Note        string `json:"note,omitempty"`
	Observation string `json:"observation,omitempty"`
	Checked     string `json:"checked,omitempty"`
	More        bool   `json:"more,omitempty"`
}

func reviewFile(owner, work string) string { return "reviews-" + cacheName(owner+"/"+work) }
func detailFor(revision string, p reviewdata.PendingReceipt, receipt interactionReceipt, review receiptReview) pendingDetail {
	if review.Receipt != receipt {
		review = receiptReview{}
	}
	raw, _ := json.Marshal([]any{revision, p, receipt, review})
	return pendingDetail{PendingReceipt: p, Version: fmt.Sprintf("%x", sha256.Sum256(raw)), Note: review.Note, Observation: review.Observation, Checked: review.Checked, More: review.Cursor != ""}
}

// Called with l.mu held. Revalidate the active session, exact pending receipt
// and saved review after releasing the lock for a potentially long browser read.
func (l *Library) reviewReceipt(parent context.Context, q request, c catalog, w work, p reviewdata.PendingReceipt, receipt interactionReceipt, reviews receiptReviews) (any, error) {
	s := l.session
	old := reviews[p.ID]
	if q.Version != detailFor(s.Revision, p, receipt, old).Version {
		return nil, errSkipped
	}
	r := old
	if r.Receipt != receipt {
		r = receiptReview{Receipt: receipt}
	}
	switch q.Action {
	case "note-receipt":
		r.Note = strings.TrimSpace(q.Note)
	case "inspect-receipt", "continue-receipt":
		if q.Limit < 0 || w.Kind != "images" && w.Kind != "video" {
			return nil, errTarget
		}
		if q.Action == "continue-receipt" && (!p.Reply || r.Cursor == "" || !numeric.MatchString(r.Root)) {
			return nil, errSkipped
		}
		if !l.profileUse.TryLock() {
			return nil, errPreviewBusy
		}
		defer l.profileUse.Unlock()
		ctx, cancel := context.WithCancel(parent)
		l.cancelInteraction = cancel
		defer func() { cancel(); l.cancelInteraction = nil }()
		l.mu.Unlock()
		err := l.observeReceipt(ctx, s, c, w, q, p, &r)
		l.mu.Lock()
		if ctx.Err() != nil || s.Revision != l.session.Revision || l.win != nil {
			return nil, errSession
		}
		if err != nil {
			return nil, err
		}
		r.Checked = time.Now().UTC().Format(time.RFC3339Nano)
	default:
		return nil, errTarget
	}
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	name := reviewFile(s.Account, w.ID)
	// Another component can update its receipt while the profile is in use.
	lease, err := l.coord.Acquire(s.Account, w.ID)
	if err != nil {
		return nil, err
	}
	defer lease.Close()
	_, book, err := l.interactions(w.ID)
	if err != nil {
		return nil, err
	}
	current := receiptReviews{}
	if err = l.read(name, &current); err != nil {
		return nil, err
	}
	if current == nil || book[q.Comment].Current != receipt || current[q.Comment] != old {
		return nil, errSkipped
	}
	current[q.Comment] = r
	if err = l.save(name, current); err != nil {
		return nil, err
	}
	return detailFor(s.Revision, p, receipt, r), nil
}

func (l *Library) observeReceipt(ctx context.Context, s session, c catalog, w work, q request, p reviewdata.PendingReceipt, r *receiptReview) error {
	profile := l.profilePath(s.Profile)
	if _, _, err := l.verifyWork(ctx, c, s.Account, profile, w); err != nil {
		return err
	}
	base := sb.DouyinCommentsRequest{CreatorAccount: s.Account, VideoID: w.ID, Note: w.Kind == "images"}
	if q.Action == "inspect-receipt" {
		*r = receiptReview{Receipt: r.Receipt, Note: r.Note}
		row, err := l.observeTarget(ctx, profile, base, p.ID)
		if errors.Is(err, sb.ErrDouyinCommentTargetPending) {
			r.Observation = "当前页面未查到原评论，请同步评论或对应楼层后再核对。"
			return nil
		}
		if err != nil {
			return err
		}
		r.Root = row.RootCommentID
		if r.Root == "" {
			r.Root = p.ID
		}
		if p.Like {
			switch {
			case row.AlreadyLiked:
				r.Observation = "当前已点赞。"
			case row.LikeKnown:
				r.Observation = "当前未点赞。"
			default:
				r.Observation = "页面未提供可核实的点赞状态。"
			}
		}
		r.LikeObservation = strings.TrimPrefix(r.Observation, "当前")
		if !p.Reply {
			return nil
		}
		if p.ID == r.Root && !row.HasReplies {
			r.Observation += "本次页面没有显示楼中楼。"
			return nil
		}
	}
	base.RootCommentID, base.Cursor, base.Limit = r.Root, r.Cursor, q.Limit
	page, err := l.web.comments(ctx, profile, base, ctx.Err)
	if err != nil {
		return err
	}
	// Keep only the independent like observation when advancing the reply scan.
	if q.Action == "continue-receipt" {
		r.Observation = ""
		if r.LikeObservation != "" {
			r.Observation = "首次读取时" + r.LikeObservation
		}
	}
	seen := map[string]bool{}
	for _, row := range page.Comments {
		if row.RootCommentID != r.Root || !numeric.MatchString(row.ID) || row.ID == r.Root || row.ID == r.Cursor || seen[row.ID] {
			return errPage
		}
		seen[row.ID] = true
		r.Seen++
		if row.Ownership == "self" && row.DirectParent == p.ID && row.ID != p.ID {
			r.Observation += "查到本人直接回复，编号 " + row.ID + "。无法确认是否来自这次提交。"
			r.Cursor = ""
			return nil
		}
	}
	if !page.Complete {
		if len(page.Comments) == 0 || page.NextCursor != page.Comments[len(page.Comments)-1].ID {
			return errPage
		}
		r.Cursor = page.NextCursor
	} else {
		r.Cursor = ""
	}
	r.Observation += fmt.Sprintf("已查看 %d 条楼中楼，尚未核实本人直接回复。", r.Seen)
	return ctx.Err()
}

// Start from the same reachable page as the locally displayed comment.
// For a pending task without a cached thread only inspect the exact ID on
// the work's initial page, without reading or marking notifications.
func (l *Library) observeTarget(ctx context.Context, profile string, base sb.DouyinCommentsRequest, target string) (sb.DouyinComment, error) {
	var zero sb.DouyinComment
	root, err := l.locateComment(ctx, base.VideoID, target)
	if err != nil {
		if !errors.Is(err, errNotCached) {
			return zero, err
		}
		row, e := l.web.relation(ctx, profile, sb.DouyinCommentRelationRequest{WorkID: base.VideoID, Note: base.Note, TargetID: target}, ctx.Err)
		if e != nil {
			return zero, e
		}
		if row.WorkID != base.VideoID || row.CID != target || !numeric.MatchString(row.AuthorUID) {
			return zero, errTarget
		}
		root = row.ReplyID
		if root == "0" {
			root = ""
		} else if !numeric.MatchString(root) || root == target {
			return zero, errTarget
		}
		return sb.DouyinComment{ID: target, RootCommentID: root, LikeKnown: row.LikeKnown, AlreadyLiked: row.Liked, HasReplies: true}, nil
	}
	if root != target {
		base.RootCommentID = root
	}
	var t thread
	if err = l.read(l.threadName(base.VideoID, base.RootCommentID), &t); err != nil {
		return zero, err
	}
	for n := 0; n < len(t.Pages); n++ {
		page, ok := t.Pages[base.Cursor]
		if !ok {
			break
		}
		for _, cached := range page.Items {
			if cached.ID != target {
				continue
			}
			base.Limit = len(page.Items)
			live, e := l.web.comments(ctx, profile, base, ctx.Err)
			if e != nil {
				return zero, e
			}
			for _, row := range live.Comments {
				if row.ID != target {
					continue
				}
				if row.RootCommentID != base.RootCommentID || row.AuthorID == "" || row.AuthorID != page.Authors[target] || strings.TrimSpace(row.Text) != strings.TrimSpace(cached.Text) {
					return zero, errTarget
				}
				return row, nil
			}
			return zero, sb.ErrDouyinCommentTargetPending
		}
		if page.Complete || page.Next == "" {
			break
		}
		base.Cursor = page.Next
	}
	return zero, errTarget
}
