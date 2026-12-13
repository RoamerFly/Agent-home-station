package douyindesktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	sb "wechat-bot/internal/stationbrowser"
)

// An opt-in lasts for this process and login revision only. Only freshly
// received, platform-dated notifications enter the queue. Never scan a saved
// notice list to fill it, even if it contains a successful manual check.
type autoStatus struct {
	Version string `json:"auto_version"`
	Likes   bool   `json:"likes"`
	Notice  string `json:"notice"`
	Next    int64  `json:"next"`
}
type autoCandidate struct {
	id, version string
	at          int64
}
type autoLikes struct {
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

func (l *Library) autoAction(q request) (autoStatus, error) {
	if _, err := l.active(); err != nil {
		return autoStatus{}, errSession
	}
	if l.autoView.Version == "" {
		l.stopAuto("")
	}
	if q.Action == "auto-status" {
		return l.autoView, nil
	}
	if q.Version != l.autoView.Version {
		return autoStatus{}, errSession
	}
	if q.Action == "auto-stop" {
		l.stopAuto("")
		return l.autoView, nil
	}
	s := l.session
	if l.auto != nil || !q.MarkRead || !q.Confirm || !s.Likes || s.NoticeAccount == "" || s.NoticeEpoch == "" || l.Filtered == nil {
		return autoStatus{}, errors.New("请先授权读取通知和评论、允许点赞，再单独确认自动点赞")
	}
	if _, err := l.Filtered(s.Account, ""); err != nil {
		return autoStatus{}, errStorage
	}
	now := time.Now()
	ctx, cancel := context.WithCancel(l.life)
	a := &autoLikes{ctx: ctx, cancel: cancel, login: s.Revision, since: now.Unix(), wake: make(chan struct{}, 1), seen: map[string]bool{}}
	l.auto = a
	l.autoView = autoStatus{Version: rand.Text(), Likes: true, Notice: "等待新通知", Next: now.Add(autoInterval).Unix()}
	go l.watchNotices(a)
	return l.autoView, nil
}

func (a *autoLikes) enqueue(items []sb.DouyinNotice, store noticeStore, now time.Time) {
	for _, n := range items {
		ev := store.Evidence[n.ID]
		if a.seen[n.ID] || n.CreatedAt <= a.since || n.CreatedAt > now.Unix() || ev.Ref.NoticeID != n.ID || ev.Ref.WorkID != n.WorkID {
			continue
		}
		if _, ok := ev.Ref.Probe(); !ok {
			continue
		}
		a.seen[n.ID] = true
		a.queue = append(a.queue, autoCandidate{n.ID, ev.Version, n.CreatedAt})
	}
	if len(a.queue) > 0 {
		select {
		case a.wake <- struct{}{}:
		default:
		}
	}
}

func (l *Library) watchNotices(a *autoLikes) {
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
func (l *Library) autoStep(a *autoLikes) time.Duration {
	if _, err := l.active(); err != nil || a.login != l.session.Revision || !l.session.Likes || l.session.NoticeAccount == "" {
		l.stopAuto("授权已变化，自动点赞已停止")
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
		l.autoView.Notice = "正在同步互动通知"
		_, err = l.noticeAction(a.ctx, request{Action: "notice-sync", Revision: a.login, MarkRead: true, Limit: sb.MaxDouyinNoticePages, poll: a})
		if l.auto == a && a.after.Pages == 0 {
			l.autoView.Next = time.Now().Add(autoInterval).Unix()
		}
	} else {
		item := a.queue[0]
		a.queue = a.queue[1:]
		l.autoView.Notice = "正在核对新评论"
		var liked bool
		liked, err = l.likeNotice(a, item)
		if liked {
			a.liked++
		} else {
			a.skipped++
		}
	}
	if l.auto != a || a.ctx.Err() != nil {
		return 0
	}
	if err != nil {
		message := "自动点赞已停止，请核对授权和抖音原页面"
		if errors.Is(err, errPending) {
			message = "点赞结果待核对，自动点赞已停止"
		}
		if errors.Is(err, errStorage) {
			message = "本机记录不可用，自动点赞已停止"
		}
		l.stopAuto(message)
		return 0
	}
	l.autoView.Notice = fmt.Sprintf("本次开启后新增点赞 %d 条，跳过 %d 条", a.liked, a.skipped)
	if len(a.queue) > 0 || a.after.Pages > 0 {
		return 0
	}
	return time.Until(time.Unix(l.autoView.Next, 0))
}

// Caller holds both locks. No request can supply a target or a cached decision.
func (l *Library) likeNotice(a *autoLikes, item autoCandidate) (bool, error) {
	s := l.session
	name := "notices-" + cacheName(s.Account+"/"+s.NoticeAccount)
	var store noticeStore
	if e := l.read(name, &store); e != nil {
		return false, e
	}
	ev := store.Evidence[item.id]
	p, ok := ev.Ref.Probe()
	if !ok || ev.Epoch != s.NoticeEpoch || ev.Version != item.version || ev.Ref.NoticeID != item.id || item.at <= a.since || item.at > time.Now().Unix() {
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
		ev.Auto = result
		store.Evidence[item.id] = ev
		return result == "已点赞", l.save(name, store)
	}
	if w.ID == "" {
		return finish("未同步该作品")
	}
	l.mu.Unlock()
	thread, err := l.resolveNotice(a.ctx, s, c, w, p)
	l.mu.Lock()
	if l.auto != a || a.ctx.Err() != nil {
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
	if r.CreatedAt <= a.since || r.CreatedAt > item.at || r.SecUID == "" {
		return finish("无法确认新评论或作者")
	}
	_, book, e := l.interactions(w.ID)
	if e != nil {
		return false, e
	}
	record := book[r.CID]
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
	result, e := l.submitLocked(a.ctx, q, s.Account, w, c, comment{ID: r.CID, Text: r.Text}, r.SecUID)
	if l.auto != a || a.ctx.Err() != nil {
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
