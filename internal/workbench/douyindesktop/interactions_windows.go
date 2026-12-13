package douyindesktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyincoord"
	"wechat-bot/internal/workbench/reviewdata"
)

type interactionReceipt struct {
	Version string `json:"version"`
	Like    string `json:"like,omitempty"`
	Reply   string `json:"reply,omitempty"`
	ReplyID string `json:"reply_id,omitempty"`
}
type interactionRecord struct {
	Current interactionReceipt
	// An older unliked receipt has no provenance. Keep it excluded.
	CheckedOnly  bool
	ManualUnlike bool
	Sent         map[string]string // text digest -> observed reply ID
}
type interactionBook map[string]interactionRecord

func (l *Library) interactions(work string) (string, interactionBook, error) {
	name := "interactions-" + cacheName(l.session.Account+"/"+work)
	book := interactionBook{}
	if err := l.read(name, &book); err != nil {
		return name, nil, err
	}
	shared, err := l.coord.Read(l.session.Account, work)
	if err != nil {
		return name, nil, err
	}
	for id, v := range shared {
		r := book[id]
		if v.Like != "" {
			r.Current.Like = v.Like
			r.ManualUnlike = v.ManualUnlike
			r.CheckedOnly = v.Like == "unliked" && !v.ManualUnlike
		}
		if v.Reply != "" {
			r.Current.Reply, r.Current.ReplyID = v.Reply, v.ReplyID
		}
		r.Current.Version = v.Version
		book[id] = r
	}
	return name, book, nil
}
func (l *Library) withReceipts(work string, p commentPage) (commentPage, error) {
	p.Authors, p.Ownership, p.Liked = nil, nil, nil
	_, book, err := l.interactions(work)
	if err != nil {
		return commentPage{}, err
	}
	for i, row := range p.Items {
		if r, ok := book[row.ID]; ok {
			p.Items[i].Receipt = &r.Current
		}
	}
	return p, nil
}

var errSkipped = errors.New("评论或互动状态已变化")
var errTarget = errors.New("作品、账号或评论已变化，请刷新后重新核对")
var errDraft = errors.New("草稿已变化，请重新打开并确认保存的内容")
var errPending = errors.New("上一次提交结果待核对，请先查看抖音原页面，工作台不会自动重发")

// Resolve only a reachable cached page, with the exact proof shown when
// the owner confirmed. Old caches remain readable but need a fresh sync.
func (l *Library) interactionTarget(q request) (work, catalog, comment, string, error) {
	var c catalog
	var w work
	var t thread
	if err := l.read(cacheName(l.session.Account), &c); err != nil {
		return w, c, comment{}, "", err
	}
	for _, v := range c.Works {
		if v.ID == q.Work {
			w = v
			break
		}
	}
	if w.ID == "" || w.Kind == "unknown" || q.Proof == "" {
		return w, c, comment{}, "", errTarget
	}
	root := q.Root
	if root == q.Comment {
		root = ""
	} else if row, err := l.cachedComment(q.Work, "", root); err != nil || !row.HasReplies {
		return w, c, comment{}, "", errTarget
	}
	if err := l.read(l.threadName(q.Work, root), &t); err != nil {
		return w, c, comment{}, "", err
	}
	for key, n := "", 0; n < len(t.Pages); n++ {
		p, ok := t.Pages[key]
		if !ok {
			break
		}
		for _, row := range p.Items {
			if row.ID == q.Comment && row.Proof == q.Proof && p.Authors[row.ID] != "" {
				return w, c, row, p.Authors[row.ID], nil
			}
		}
		if p.Complete || p.Next == "" {
			break
		}
		key = p.Next
	}
	return w, c, comment{}, "", errTarget
}

// Called with mu held. Only the browser operation releases it, allowing
// disconnect and permission changes to cancel pending submissions. The
// profile lock excludes concurrent live reads, login and other writers.
func (l *Library) interactLocked(parent context.Context, q request) (any, error) {
	owner, err := l.active()
	reply, check := q.Action == "reply", q.Action == "check-like"
	if err != nil || !numeric.MatchString(q.Work) || !numeric.MatchString(q.Root) || !numeric.MatchString(q.Comment) ||
		!check && !q.Confirm || reply && (!l.session.Replies || l.SavedDraft == nil) || !reply && !l.session.Likes {
		return nil, errSession
	}
	if !l.profileUse.TryLock() {
		return nil, errPreviewBusy
	}
	defer l.profileUse.Unlock()
	w, c, row, author, err := l.interactionTarget(q)
	if err != nil {
		return nil, err
	}
	return l.submitLocked(parent, q, owner, w, c, row, author)
}

// Both paths hold profileUse and mu. Manual requests require a reachable
// cache proof above. The worker instead passes the just-verified browser row.
func (l *Library) submitLocked(parent context.Context, q request, owner string, w work, c catalog, row comment, author string) (any, error) {
	reply, check := q.Action == "reply", q.Action == "check-like"
	lease, err := l.coord.Acquire(owner, q.Work)
	if err != nil {
		return nil, err
	}
	defer lease.Close()
	prior := lease.Get(q.Comment)
	name, book, err := l.interactions(q.Work)
	if err != nil {
		return nil, err
	}
	record := book[q.Comment]
	receipt := record.Current
	if q.autoReply != nil && prior.Reply != "" {
		if prior.Reply == "uncertain" {
			return nil, douyincoord.ErrPending
		}
		return nil, douyincoord.ErrDuplicate
	}
	if receipt.Version != q.Version {
		if q.Action == "like" && q.beforeReview != nil {
			return nil, errSkipped
		}
		return nil, errors.New("互动记录已变化，请刷新评论核对结果")
	}
	if reply && prior.Reply == "accepted" {
		// Only this desktop knows whether a deliberately edited follow-up
		// differs from its prior reply. A station receipt has no private digest.
		local := false
		for _, seen := range record.Sent {
			if seen == prior.ReplyID {
				local = true
				break
			}
		}
		if !local || q.beforeReview != nil {
			return nil, douyincoord.ErrDuplicate
		}
	}
	if q.Action == "like" && prior.Like == "liked" {
		return nil, errAlreadyLiked
	}
	if q.Action == "like" && q.beforeReview != nil && prior.ManualUnlike {
		return nil, errSkipped
	}
	var text, digest string
	if reply {
		if receipt.Reply == "uncertain" {
			return nil, errPending
		}
		text, err = l.replyText(parent, owner, q)
		if q.autoReply != nil && err != nil {
			return nil, err
		}
		if err != nil || strings.TrimSpace(text) == "" {
			return nil, errDraft
		}
		digest = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(text))))
		if record.Sent[digest] != "" {
			return nil, errors.New("这条回复已有回执，请勿重复发送")
		}
	} else if !check && receipt.Like == "uncertain" {
		return nil, errPending
	}
	ctx, cancel := context.WithCancel(parent)
	l.cancelInteraction = cancel
	defer func() { cancel(); l.cancelInteraction = nil }()
	profile := l.profilePath(l.session.Profile)
	root := q.Root
	if root == row.ID {
		root = ""
	}
	persist := func(next interactionReceipt) error {
		next.Version = rand.Text()
		shared := prior
		shared.Version = next.Version
		if reply {
			shared.LegacyReply = false
			shared.Reply, shared.ReplyID = next.Reply, next.ReplyID
		} else {
			shared.LegacyLike = false
			shared.Like, shared.ManualUnlike = next.Like, record.ManualUnlike
		}
		// Persist the cross-process intent before permitting the browser
		// to click. Keep the account lock through both durable receipts.
		if e := lease.Put(row.ID, shared); e != nil {
			return e
		}
		record.Current = next
		book[row.ID] = record
		return l.save(name, book)
	}
	reserved := false
	manual := record.ManualUnlike || receipt.Like == "unliked" && !record.CheckedOnly
	record.ManualUnlike = manual
	before := func(call context.Context) error {
		if q.beforeReview != nil {
			if e := q.beforeReview(call); e != nil {
				return e
			}
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		if reserved || call.Err() != nil || ctx.Err() != nil || l.session.Revision != q.Revision {
			return errSession
		}
		pending := receipt
		if reply {
			current, e := l.replyText(call, owner, q)
			if q.autoReply != nil && e != nil {
				return e
			}
			if e != nil || current != text {
				return errDraft
			}
			pending.Reply, pending.ReplyID = "uncertain", ""
		} else {
			pending.Like = "uncertain"
			if q.Action == "unlike" {
				record.ManualUnlike = true
			}
		}
		if err := persist(pending); err != nil {
			return err
		}
		reserved = true
		return nil
	}
	// Recheck ownership even for a read-only reconciliation. Never infer
	// acceptance from a successful click or a matching pre-existing reply.
	var state, code, remote string
	l.mu.Unlock()
	_, _, err = l.verifyWork(ctx, c, owner, profile, w)
	if err == nil && ctx.Err() == nil {
		if reply {
			result, e := l.web.reply(ctx, profile, sb.DouyinInteractionRequest{CreatorAccount: owner, Note: w.Kind == "images", VideoID: w.ID, Kind: sb.DouyinInteractionReplyComment, RootCommentID: root, CommentID: row.ID, ExpectedAuthorID: author, ExpectedCommentSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(row.Text)))), Text: text, BeforeSubmit: before}, ctx.Err)
			state, code, remote, err = result.State, result.Code, result.RemoteID, e
		} else {
			req := sb.DouyinCommentLikeRequest{CreatorAccount: owner, Note: w.Kind == "images", VideoID: w.ID, CommentID: row.ID, RootCommentID: root, ExpectedAuthorID: author, ExpectedText: row.Text, Unlike: q.Action == "unlike", Submitted: check}
			if !check {
				req.BeforeSubmit = before
			}
			result, e := l.web.like(ctx, profile, req, ctx.Err)
			state, code, err = result.State, result.Code, e
		}
	}
	l.mu.Lock()
	switch {
	case reply && reserved && err == nil && state == sb.DouyinInteractionApplied && code == "applied" && numeric.MatchString(remote):
		// A previously recorded ID cannot establish a second submission.
		if remote == row.ID || lease.SeenReply(remote) {
			return record.Current, nil
		}
		for _, previous := range book {
			for _, seen := range previous.Sent {
				if seen == remote {
					if l.session.Revision != q.Revision {
						return nil, errSession
					}
					return record.Current, nil
				}
			}
		}
		receipt.Reply, receipt.ReplyID = "accepted", remote
		if record.Sent == nil {
			record.Sent = map[string]string{}
		}
		record.Sent[digest] = remote
	case !reply && err == nil && state == sb.DouyinInteractionApplied && (code == "already_applied" || reserved && code == "applied"):
		receipt.Like = "liked"
		if !check {
			record.ManualUnlike = q.Action == "unlike"
			record.CheckedOnly = false
		}
		if q.Action == "unlike" {
			receipt.Like = "unliked"
		}
	case check && code == "receipt_not_found" && errors.Is(err, sb.ErrDouyinInteractionUnknown):
		record.CheckedOnly = !record.ManualUnlike
		receipt.Like = "unliked"
	case reserved && state != sb.DouyinInteractionCancelled && !(state == sb.DouyinInteractionFailed && code == "platform_rejected"):
		receipt = record.Current
	default:
		if reserved {
			// A proven cancellation or rejection left the visible state unchanged.
			if e := lease.Put(row.ID, prior); e != nil {
				return nil, errPending
			}
			record.ManualUnlike = manual
			record.Current = receipt
			book[row.ID] = record
			if e := l.save(name, book); e != nil {
				return nil, errPending
			}
		}
		if errors.Is(err, sb.ErrDouyinWebLoginRequired) {
			return nil, sb.ErrDouyinWebLoginRequired
		}
		if errors.Is(err, reviewdata.ErrDraftProtected) || errors.Is(err, reviewdata.ErrFiltered) || errors.Is(err, errSkipped) || errors.Is(err, errDraft) || errors.Is(err, errStorage) {
			return nil, err
		}
		if code == "platform_rejected" || code == "platform_rate_limited" {
			return nil, errors.New("抖音拒绝或限制了本次互动，请稍后检查原页面")
		}
		if !reserved && q.Action == "like" && q.beforeReview != nil && (code == "comment_unavailable" || code == "comment_changed" || code == "comment_author_changed" || code == "comment_identity_ambiguous") {
			return nil, errSkipped
		}
		if code == "comment_unavailable" || code == "comment_changed" || code == "creator_changed" || err != nil && code == "" {
			return nil, errTarget
		}
		return nil, errors.New("未能核对抖音页面或操作控件，请刷新评论并检查登录")
	}
	if receipt != record.Current || !reserved {
		if err = persist(receipt); err != nil {
			return nil, errPending
		}
	}
	if l.session.Revision != q.Revision {
		return nil, errSession
	}
	if q.Action == "like" && q.beforeReview != nil && code == "already_applied" {
		return nil, errAlreadyLiked
	}
	return record.Current, nil
}
