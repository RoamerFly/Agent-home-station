package douyindesktop

import (
	"context"
	"errors"
	"strings"
	"time"

	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyin"
)

// A saved display result is never authority to perform an interaction.
type noticeEvidence struct {
	Reply          *autoReplyResult
	Ref            douyin.Notice
	Epoch, Version string
	Last           *noticeCheck
	Auto           string
}
type noticeCheck struct {
	State  string `json:"state"`
	At     string `json:"at,omitempty"`
	Author string `json:"author,omitempty"`
	Text   string `json:"text,omitempty"`
	Parent string `json:"parent,omitempty"`
	Root   string `json:"root,omitempty"`
}

func (store noticeStore) view(s session) noticeList {
	out := store.List
	if !s.Comments {
		return out
	}
	out.Items = append([]noticeEntry(nil), out.Items...)
	for i, n := range out.Items {
		ev, ok := store.Evidence[n.ID]
		switch {
		case !ok || ev.Epoch != s.NoticeEpoch:
			out.Items[i].Check = &noticeCheck{State: "resync"}
		case ev.Ref.DetailStatus == "conflict":
			out.Items[i].Check = &noticeCheck{State: "conflict"}
		default:
			if _, ok := ev.Ref.Probe(); !ok {
				out.Items[i].Check = &noticeCheck{State: "unresolved"}
				continue
			}
			out.Items[i].Reply = ev.Reply
			out.Items[i].Auto = ev.Auto
			out.Items[i].Version = ev.Version
			out.Items[i].Check = ev.Last
		}
	}
	return out
}

type noticeThread struct {
	Target, Root, Parent sb.DouyinCommentRelation
	Decision             douyin.Decision
}

func noticeComment(row sb.DouyinCommentRelation) douyin.Comment {
	return douyin.Comment{CID: row.CID, WorkID: row.WorkID, ReplyID: row.ReplyID, ReplyToReplyID: row.ReplyToReplyID, AuthorUID: row.AuthorUID}
}

// Only inspect the page naturally loaded for a specific saved notification.
// If a child isn't in the preview, request only its exact thread.
func (l *Library) resolveNotice(ctx context.Context, s session, c catalog, w work, p douyin.Probe) (noticeThread, error) {
	var thread noticeThread
	profile := l.profilePath(s.Profile)
	if _, _, err := l.verifyWork(ctx, c, s.Account, profile, w); err != nil {
		return thread, err
	}
	read := func(id, root string) (sb.DouyinCommentRelation, error) {
		if ctx.Err() != nil {
			return sb.DouyinCommentRelation{}, ctx.Err()
		}
		q := sb.DouyinCommentRelationRequest{Note: w.Kind == "images", WorkID: w.ID, TargetID: id}
		row, err := l.web.relation(ctx, profile, q, ctx.Err)
		if errors.Is(err, sb.ErrDouyinCommentTargetPending) && root != "" && ctx.Err() == nil {
			q.RootID, q.ExpandRoot = root, true
			row, err = l.web.relation(ctx, profile, q, ctx.Err)
		}
		if err != nil {
			return sb.DouyinCommentRelation{}, err
		}
		if row.WorkID != w.ID || row.CID != id || root != "" && row.ReplyID != root || !numeric.MatchString(row.AuthorUID) || strings.TrimSpace(row.Text) == "" || len(row.Text) > 8192 {
			return sb.DouyinCommentRelation{}, errTarget
		}
		return row, nil
	}
	proof := p.Policy
	row, err := read(p.Target, p.Root)
	if err != nil {
		return thread, err
	}
	if row.WorkID != proof.WorkID || p.Parent != "" && p.Parent != row.ReplyToReplyID {
		return thread, errTarget
	}
	thread.Target = row
	proof.Target = noticeComment(row)
	if row.ReplyID != "0" {
		rootID, parentID := row.ReplyID, row.ReplyToReplyID
		if !numeric.MatchString(rootID) || rootID == row.CID {
			return thread, errTarget
		}
		thread.Root, err = read(rootID, "")
		if err != nil {
			return thread, err
		}
		root := noticeComment(thread.Root)
		if root.ReplyID != "0" || root.ReplyToReplyID != "0" {
			return thread, errTarget
		}
		proof.Root = &root
		if parentID != "0" && parentID != rootID {
			if !numeric.MatchString(parentID) || parentID == row.CID {
				return thread, errTarget
			}
			thread.Parent, err = read(parentID, rootID)
			if err != nil {
				return thread, err
			}
			parent := noticeComment(thread.Parent)
			if parent.ReplyToReplyID == parent.CID || parent.ReplyToReplyID == row.CID {
				return thread, errTarget
			}
			proof.Parent = &parent
		}
	}
	account, current, err := l.web.identity(ctx, profile, ctx.Err)
	if err != nil {
		return thread, err
	}
	if account != s.NoticeAccount || current != s.Account {
		return thread, sb.ErrDouyinNoticeAccountChanged
	}
	proof.ContextReady = true
	proof.CurrentCreatorAccount, proof.NoticeCreatorAccount, proof.WorksCreatorAccount = current, s.Account, s.Account
	thread.Decision = douyin.Classify(proof)
	return thread, ctx.Err()
}

// Called with l.mu held. Keep the profile exclusive during verification but
// allow disconnect and permission revocation to interrupt the browser read.
func (l *Library) checkNotice(parent context.Context, q request) (noticeCheck, error) {
	var out noticeCheck
	s := l.session
	if _, e := l.active(); e != nil || s.NoticeAccount == "" || !numeric.MatchString(q.Notice) || q.Version == "" {
		return out, errSession
	}
	if !l.profileUse.TryLock() {
		return out, errPreviewBusy
	}
	defer l.profileUse.Unlock()
	name := "notices-" + cacheName(s.Account+"/"+s.NoticeAccount)
	var store noticeStore
	if err := l.read(name, &store); err != nil {
		return out, err
	}
	ev, ok := store.Evidence[q.Notice]
	p, valid := ev.Ref.Probe()
	if !ok || !valid || ev.Ref.NoticeID != q.Notice || ev.Epoch != s.NoticeEpoch || ev.Version != q.Version || q.Work != ev.Ref.WorkID {
		return out, errTarget
	}
	var c catalog
	if err := l.read(cacheName(s.Account), &c); err != nil {
		return out, err
	}
	var w work
	for _, item := range c.Works {
		if item.ID == q.Work && (item.Kind == "video" || item.Kind == "images") {
			w = item
			break
		}
	}
	if w.ID == "" {
		return out, errTarget
	}
	ctx, cancel := context.WithCancel(parent)
	l.cancelInteraction = cancel
	defer func() { cancel(); l.cancelInteraction = nil }()
	l.mu.Unlock()
	thread, err := l.resolveNotice(ctx, s, c, w, p)
	l.mu.Lock()
	if ctx.Err() != nil || l.session.Revision != s.Revision || l.win != nil {
		return out, errSession
	}
	out.At = time.Now().UTC().Format(time.RFC3339)
	switch {
	case errors.Is(err, sb.ErrDouyinCommentTargetPending):
		out.State = "pending"
	case err != nil:
		if errors.Is(err, sb.ErrDouyinWebLoginRequired) || errors.Is(err, sb.ErrDouyinNoticeAccountChanged) || errors.Is(err, errSession) {
			return noticeCheck{}, err
		}
		return noticeCheck{}, errors.New("无法核实本人作品或评论关系，请检查登录并重新同步")
	default:
		out.State = thread.Decision.Reason
		if thread.Decision.Eligible {
			out.Author, out.Text = thread.Target.AuthorName, thread.Target.Text
			out.Root, out.Parent = thread.Root.Text, thread.Parent.Text
		}
	}
	ev.Last = &out
	store.Evidence[q.Notice] = ev
	return out, l.save(name, store)
}
