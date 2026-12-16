package douyindesktop

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"wechat-bot/internal/workbench/douyin"
	"wechat-bot/internal/workbench/douyincoord"
	"wechat-bot/internal/workbench/reviewdata"
)

type autoResponder interface {
	DouyinModel(context.Context) (reviewdata.AutoReplyModel, error)
	CheckDouyinReply(context.Context, reviewdata.AutoReplyInput, bool) error
	ComposeDouyinReply(context.Context, reviewdata.AutoReplyInput) (string, error)
}

type autoReplyResult struct {
	State string `json:"state"`
	Model string `json:"model,omitempty"`
	Body  string `json:"body,omitempty"`
	ID    string `json:"reply_id,omitempty"`
}

// Private, never decoded from a desktop request. This answer is not a draft
// and must not claim a human's draft revision or overwrite an empty edit.
type generatedReply struct {
	input reviewdata.AutoReplyInput
	text  string
}

func (l *Library) replyText(ctx context.Context, owner string, q request) (string, error) {
	if q.autoReply == nil {
		return l.SavedDraft(owner, q.Work, q.Comment, q.Draft)
	}
	r := q.autoReply
	if ctx.Err() != nil || l.auto == nil || l.auto.replies == nil || r.input.Model != l.auto.replies.model ||
		!l.session.Replies || owner != r.input.Owner || q.Work != r.input.Work || q.Comment != r.input.ID {
		return "", errSession
	}
	if e := l.Responder.CheckDouyinReply(ctx, r.input, false); e != nil {
		return "", e
	}
	return r.text, nil
}

// The browser profile stays exclusive across generation, fresh relation
// check and submission. Release mu for network I/O so revocation can cancel.
func (l *Library) replyNotice(g *autoGrant, s session, c catalog, w work, p douyin.Probe, thread noticeThread, record interactionRecord, ev *noticeEvidence, finish func(string) (bool, error)) (bool, error) {
	if record.Current.Reply == "uncertain" {
		return finish("已有待核对记录")
	}
	if record.Current.Reply != "" || len(record.Sent) > 0 {
		return finish("已有回复回执")
	}
	r := thread.Target
	in := reviewdata.AutoReplyInput{Model: g.model, Owner: s.Account, Work: w.ID, ID: r.CID, Author: r.AuthorName, Text: r.Text, Root: thread.Root.Text, Parent: thread.Parent.Text}
	resolveError := func(e error) (bool, error) {
		switch {
		case errors.Is(e, reviewdata.ErrDraftProtected), errors.Is(e, reviewdata.ErrFiltered):
			return finish(e.Error())
		case errors.Is(e, douyincoord.ErrDuplicate), errors.Is(e, douyincoord.ErrPending):
			return finish(e.Error())
		case errors.Is(e, errSkipped):
			return finish("评论或过滤条件已变化")
		default:
			return false, e
		}
	}
	if e := l.Responder.CheckDouyinReply(g.ctx, in, false); e != nil {
		return resolveError(e)
	}
	l.autoView.Notice = "正在生成自动回复"
	call, cancel := context.WithTimeout(g.ctx, 5*time.Minute)
	l.mu.Unlock()
	text, e := l.Responder.ComposeDouyinReply(call, in)
	if e == nil {
		e = call.Err()
	}
	cancel()
	l.mu.Lock()
	if g.ctx.Err() != nil {
		return false, errSession
	}
	if e != nil {
		return resolveError(e)
	}
	if strings.TrimSpace(text) == "" {
		return false, errDraft
	}
	l.autoView.Notice = "正在核对回复对象"
	l.mu.Unlock()
	current, e := l.resolveNotice(g.ctx, s, c, w, p)
	l.mu.Lock()
	if g.ctx.Err() != nil {
		return false, errSession
	}
	if e != nil {
		return false, e
	}
	if !reflect.DeepEqual(thread, current) {
		return finish("生成期间评论关系已变化")
	}
	root := r.ReplyID
	if root == "0" {
		root = r.CID
	}
	q := request{Action: "reply", Confirm: true, Revision: s.Revision, Work: w.ID, Root: root, Comment: r.CID, Version: record.Current.Version,
		autoReply: &generatedReply{input: in, text: text}}
	q.beforeReview = func(ctx context.Context) error {
		return l.Responder.CheckDouyinReply(ctx, in, true)
	}
	l.autoView.Notice = "正在提交自动回复"
	result, e := l.submitLocked(g.ctx, q, s.Account, w, c, comment{ID: r.CID, Text: r.Text}, r.SecUID)
	if g.ctx.Err() != nil {
		return false, errSession
	}
	if e != nil {
		return resolveError(e)
	}
	receipt, ok := result.(interactionReceipt)
	ev.Reply = &autoReplyResult{Model: g.model.Label, Body: text}
	if !ok || receipt.Reply != "accepted" || receipt.ReplyID == "" {
		if _, e = finish("提交结果待核对"); e != nil {
			return false, e
		}
		return false, errPending
	}
	ev.Reply.ID = receipt.ReplyID
	return finish("已收到回复编号")
}
