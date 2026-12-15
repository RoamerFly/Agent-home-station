package douyindesktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/creatorcoord"
	"wechat-bot/internal/workbench/reviewdata"
)

// An opt-in lasts for this process and login revision only. Only freshly
// received, platform-dated notifications enter the queue. Never scan a saved
// notice list to fill it, even if it contains a successful manual check.
type autoStatus struct {
	Replies     bool   `json:"replies"`
	ReplyNotice string `json:"reply_notice"`
	Version     string `json:"auto_version"`
	Likes       bool   `json:"likes"`
	Notice      string `json:"notice"`
	Next        int64  `json:"next"`
}
type autoGrant struct {
	ctx    context.Context
	cancel context.CancelFunc
	since  int64
	reply  bool
	model  reviewdata.AutoReplyModel
}

type autoCandidate struct {
	grant       *autoGrant
	id, version string
	at          int64
}
type autoRun struct {
	likes, replies *autoGrant
	replied        int
	ctx            context.Context
	cancel         context.CancelFunc
	login          string
	since          int64
	wake           chan struct{}
	queue          []autoCandidate
	seen           map[string]bool
	after          sb.DouyinNoticeCheckpoint
	liked, skipped int
}

const autoInterval = 30 * time.Minute

func (l *Library) stopAuto(message string) {
	if l.auto != nil {
		l.auto.cancel()
		l.auto = nil
	}
	l.autoView = autoStatus{Version: rand.Text(), Notice: message}
}

// Each switch has its own activation time and cancellation scope. Stopping
// one does not restart the other, nor can a re-enable reclaim queued work.
func (l *Library) disableAuto(reply bool, message string) {
	a := l.auto
	if a == nil {
		return
	}
	if reply && a.replies != nil {
		a.replies.cancel()
		a.replies = nil
		l.autoView.Replies = false
		l.autoView.ReplyNotice = message
	} else if !reply && a.likes != nil {
		a.likes.cancel()
		a.likes = nil
		l.autoView.Likes = false
	}
	if a.likes == nil && a.replies == nil {
		l.stopAuto(message)
		return
	}
	l.autoView.Version = rand.Text()
	l.autoView.Notice = "等待新通知"
}

func (l *Library) ModelChanged() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.autoView.Replies {
		l.disableAuto(true, "AI 设置已变化，自动回复已停止")
	} else {
		// Invalidate any preview currently checking a station connection.
		l.autoView.Version = rand.Text()
	}
}

func (l *Library) autoAction(ctx context.Context, q request) (any, error) {
	if _, err := l.active(); err != nil {
		return nil, errSession
	}
	if l.autoView.Version == "" {
		l.stopAuto("")
	}
	if q.Action == "auto-status" {
		return l.autoView, nil
	}
	if q.Version != l.autoView.Version {
		return nil, errSession
	}
	reply := q.Action == "reply-preview" || q.Action == "reply-start" || q.Action == "reply-stop"
	if q.Action == "auto-stop" || q.Action == "reply-stop" {
		l.disableAuto(reply, "")
		return l.autoView, nil
	}
	s := l.session
	if s.NoticeAccount == "" || s.NoticeEpoch == "" || l.Filtered == nil || !reply && (!s.Likes || l.autoView.Likes) || reply && (!s.Replies || l.autoView.Replies || l.Responder == nil) {
		return nil, errors.New("请先核对评论、互动通知和对应的互动授权")
	}
	if _, err := l.Filtered(s.Account, ""); err != nil {
		return nil, errStorage
	}
	var model reviewdata.AutoReplyModel
	if reply {
		l.mu.Unlock()
		m, e := l.Responder.DouyinModel(ctx)
		l.mu.Lock()
		if e != nil {
			return nil, e
		}
		if m.Config == "" || q.Version != l.autoView.Version || s.Revision != l.session.Revision || l.win != nil || ctx.Err() != nil {
			return nil, errSession
		}
		model = m
		data, _ := json.Marshal([]any{s.Revision, q.Version, m})
		proof := fmt.Sprintf("%x", sha256.Sum256(data))
		if q.Action == "reply-preview" {
			return map[string]any{"proof": proof, "model": m.Label, "inherit": m.Inherit}, nil
		}
		if q.Proof != proof {
			return nil, errors.New("AI 或人格已变化，请重新确认自动回复")
		}
	}
	if !q.MarkRead || !q.Confirm || ctx.Err() != nil {
		return nil, errSession
	}
	now := time.Now()
	a := l.auto
	if a == nil {
		release, err := creatorcoord.Claim(l.base, "douyin", s.NoticeAccount)
		if err != nil {
			return nil, err
		}
		life, cancel := context.WithCancel(l.life)
		a = &autoRun{ctx: life, cancel: cancel, login: s.Revision, since: now.Unix(), wake: make(chan struct{}, 1), seen: map[string]bool{}}
		l.auto = a
		l.autoView = autoStatus{Next: now.Add(autoInterval).Unix()}
		go func() { defer release(); l.watchNotices(a) }()
	}
	life, cancel := context.WithCancel(a.ctx)
	g := &autoGrant{ctx: life, cancel: cancel, since: now.Unix(), reply: reply, model: model}
	if reply {
		a.replies = g
		l.autoView.Replies = true
		l.autoView.ReplyNotice = ""
	} else {
		a.likes = g
		l.autoView.Likes = true
	}
	l.autoView.Version = rand.Text()
	l.autoView.Notice = "等待新通知"
	return l.autoView, nil
}

func (a *autoRun) enqueue(items []sb.DouyinNotice, store noticeStore, now time.Time) {
	for _, n := range items {
		ev := store.Evidence[n.ID]
		if a.seen[n.ID] || n.CreatedAt <= a.since || n.CreatedAt > now.Unix() || ev.Ref.NoticeID != n.ID || ev.Ref.WorkID != n.WorkID {
			continue
		}
		if _, ok := ev.Ref.Probe(); !ok {
			continue
		}
		a.seen[n.ID] = true
		for _, g := range []*autoGrant{a.likes, a.replies} {
			if g != nil && n.CreatedAt > g.since {
				a.queue = append(a.queue, autoCandidate{grant: g, id: n.ID, version: ev.Version, at: n.CreatedAt})
			}
		}
	}
	if len(a.queue) > 0 {
		select {
		case a.wake <- struct{}{}:
		default:
		}
	}
}

func (l *Library) watchNotices(a *autoRun) {
	timer := time.NewTimer(autoInterval)
	defer timer.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.wake:
		case <-timer.C:
		}
		l.mu.Lock()
		if l.auto != a || a.ctx.Err() != nil {
			l.mu.Unlock()
			return
		}
		wait := l.autoStep(a)
		l.mu.Unlock()
		timer.Reset(wait)
	}
}

// Take the same exclusive browser lease as manual interactions. Yield it
// between pages and between targets. A busy player is not a failed like.
func (l *Library) autoStep(a *autoRun) time.Duration {
	if _, err := l.active(); err != nil || a.login != l.session.Revision || a.likes != nil && !l.session.Likes || a.replies != nil && !l.session.Replies || l.session.NoticeAccount == "" {
		l.stopAuto("授权已变化，自动互动已停止")
		return 0
	}
	wait := time.Until(time.Unix(l.autoView.Next, 0))
	if wait > 0 && len(a.queue) == 0 && a.after.Pages == 0 {
		return wait
	}
	if !l.profileUse.TryLock() {
		l.autoView.Notice = "等待浏览器空闲"
		return 5 * time.Second
	}
	defer l.profileUse.Unlock()
	var err error
	if len(a.queue) == 0 {
		if g := a.replies; g != nil {
			l.mu.Unlock()
			m, e := l.Responder.DouyinModel(g.ctx)
			l.mu.Lock()
			if g.ctx.Err() != nil {
				return 0
			}
			if e != nil || m != g.model {
				l.disableAuto(true, "AI 或人格已变化，自动回复已停止")
				if l.auto != a {
					return 0
				}
			}
		}
		l.autoView.Notice = "正在同步互动通知"
		_, err = l.noticeAction(a.ctx, request{Action: "notice-sync", Revision: a.login, MarkRead: true, Limit: sb.MaxDouyinNoticePages, poll: a})
		if l.auto == a && a.after.Pages == 0 {
			l.autoView.Next = time.Now().Add(autoInterval).Unix()
		}
	} else {
		item := a.queue[0]
		a.queue = a.queue[1:]
		if item.grant.ctx.Err() != nil {
			return 0
		}
		l.autoView.Notice = "正在核对新评论"
		var applied bool
		applied, err = l.processNotice(a, item)
		if item.grant.ctx.Err() != nil {
			return 0
		}
		if err != nil && item.grant.reply {
			message := "自动回复已停止，请核对 AI、账号授权和抖音原页面"
			if errors.Is(err, errPending) {
				message = "回复结果待核对，自动回复已停止"
			}
			l.disableAuto(true, message)
			return 0
		}
		if !applied {
			a.skipped++
		} else if item.grant.reply {
			a.replied++
		} else {
			a.liked++
		}
	}
	if l.auto != a || a.ctx.Err() != nil {
		return 0
	}
	if err != nil {
		message := "自动互动已停止，请核对授权和抖音原页面"
		if errors.Is(err, errPending) {
			message = "点赞结果待核对，自动点赞已停止"
		}
		if errors.Is(err, errStorage) {
			message = "本机记录不可用，自动互动已停止"
		}
		l.stopAuto(message)
		return 0
	}
	l.autoView.Notice = fmt.Sprintf("本次开启后新增点赞 %d 条，跳过 %d 条", a.liked, a.skipped)
	if a.replies != nil || a.replied > 0 {
		l.autoView.Notice = fmt.Sprintf("本轮累计回复 %d 条，跳过 %d 项", a.replied, a.skipped)
		if a.likes != nil || a.liked > 0 {
			l.autoView.Notice = fmt.Sprintf("新增点赞 %d 条，", a.liked) + l.autoView.Notice
		}
	}
	if len(a.queue) > 0 || a.after.Pages > 0 {
		return 0
	}
	return time.Until(time.Unix(l.autoView.Next, 0))
}

// Caller holds both locks. No request can supply a target or a cached decision.
func (l *Library) processNotice(a *autoRun, item autoCandidate) (bool, error) {
	s := l.session
	name := "notices-" + cacheName(s.Account+"/"+s.NoticeAccount)
	var store noticeStore
	if e := l.read(name, &store); e != nil {
		return false, e
	}
	ev := store.Evidence[item.id]
	p, ok := ev.Ref.Probe()
	if !ok || ev.Epoch != s.NoticeEpoch || ev.Version != item.version || ev.Ref.NoticeID != item.id || item.at <= item.grant.since || item.at > time.Now().Unix() {
		return false, nil
	}
	var c catalog
	if e := l.read(cacheName(s.Account), &c); e != nil {
		return false, e
	}
	var w work
	for _, v := range c.Works {
		if v.ID == ev.Ref.WorkID && (v.Kind == "images" || v.Kind == "video") {
			w = v
			break
		}
	}
	finish := func(result string) (bool, error) {
		if item.grant.reply {
			if ev.Reply == nil {
				ev.Reply = &autoReplyResult{}
			}
			ev.Reply.State = result
		} else {
			ev.Auto = result
		}
		store.Evidence[item.id] = ev
		return result == "已点赞" || result == "已收到回复编号", l.save(name, store)
	}
	if w.ID == "" {
		return finish("未同步该作品")
	}
	l.mu.Unlock()
	thread, err := l.resolveNotice(item.grant.ctx, s, c, w, p)
	l.mu.Lock()
	if l.auto != a || item.grant.ctx.Err() != nil {
		return false, errSession
	}
	if errors.Is(err, sb.ErrDouyinCommentTargetPending) || errors.Is(err, errTarget) {
		return finish("评论关系未核实")
	}
	if err != nil {
		return false, err
	}
	r := thread.Target
	ev.Last = &noticeCheck{At: time.Now().UTC().Format(time.RFC3339), State: thread.Decision.Reason}
	if !thread.Decision.Eligible {
		return finish("不在互动范围")
	}
	ev.Last.Text, ev.Last.Author, ev.Last.Root, ev.Last.Parent = r.Text, r.AuthorName, thread.Root.Text, thread.Parent.Text
	if r.CreatedAt <= item.grant.since || r.CreatedAt > item.at || r.SecUID == "" {
		return finish("无法确认新评论或作者")
	}
	_, book, e := l.interactions(w.ID)
	if e != nil {
		return false, e
	}
	record := book[r.CID]
	if item.grant.reply {
		return l.replyNotice(item.grant, s, c, w, p, thread, record, &ev, finish)
	}
	receipt := record.Current
	switch {
	case record.ManualUnlike || receipt.Like == "unliked" && !record.CheckedOnly:
		return finish("手动取消过")
	case receipt.Like == "uncertain":
		return finish("已有待核对记录")
	case r.Liked || receipt.Like == "liked":
		return finish("原已点赞")
	}
	filtered, e := l.Filtered(s.Account, r.Text)
	if e != nil {
		return false, e
	}
	if filtered {
		return finish("命中过滤词")
	}
	root := r.ReplyID
	if root == "0" {
		root = r.CID
	}
	q := request{Action: "like", Work: w.ID, Root: root, Comment: r.CID, Confirm: true, Revision: s.Revision, Version: receipt.Version}
	q.beforeReview = func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		blocked, e := l.Filtered(s.Account, r.Text)
		if e != nil {
			return errStorage
		}
		if blocked {
			return errSkipped
		}
		return nil
	}
	result, e := l.submitLocked(item.grant.ctx, q, s.Account, w, c, comment{ID: r.CID, Text: r.Text}, r.SecUID)
	if l.auto != a || item.grant.ctx.Err() != nil {
		return false, errSession
	}
	if errors.Is(e, errAlreadyLiked) {
		return finish("原已点赞")
	}
	if errors.Is(e, errSkipped) {
		return finish("评论或过滤条件已变化")
	}
	if e != nil {
		return false, e
	}
	if receipt, ok := result.(interactionReceipt); !ok || receipt.Like != "liked" {
		if _, e = finish("提交结果待核对"); e != nil {
			return false, e
		}
		return false, errPending
	}
	return finish("已点赞")
}
