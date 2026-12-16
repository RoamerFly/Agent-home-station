package douyindesktop

import (
	"context"
	"crypto/rand"
	"errors"
	"reflect"
	"sort"
	"time"
	"wechat-bot/internal/workbench/douyin"

	sb "wechat-bot/internal/stationbrowser"
)

// Display only. Candidate paths and raw account IDs stay out of the UI.
type noticeEntry struct {
	Reply    *autoReplyResult `json:"auto_reply,omitempty"`
	Auto     string           `json:"auto_like,omitempty"`
	Version  string           `json:"version,omitempty"`
	Check    *noticeCheck     `json:"check,omitempty"`
	ID       string           `json:"id"`
	Work     string           `json:"work_id"`
	Type     int              `json:"type"`
	Time     time.Time        `json:"time"`
	Observed bool             `json:"observed"`
}
type noticeList struct {
	Items    []noticeEntry `json:"items"`
	Cursor   string        `json:"cursor"`
	Pages    int           `json:"pages"`
	Progress string        `json:"progress"`
	Updated  time.Time     `json:"updated"`
}
type noticeStore struct {
	Evidence map[string]noticeEvidence
	List     noticeList
	After    sb.DouyinNoticeCheckpoint
}

func noticeError(err error) error {
	for _, known := range []error{sb.ErrDouyinWebLoginRequired, sb.ErrDouyinNoticeAccountChanged, sb.ErrDouyinNoticeMarksRead, sb.ErrDouyinNoticeCursorChanged} {
		if errors.Is(err, known) {
			return known
		}
	}
	return errors.New("未能读取互动通知，请检查抖音网页登录与验证。本机记录已保留")
}

func (l *Library) noticeAction(ctx context.Context, q request) (any, error) {
	s := l.session
	path := l.profilePath(s.Profile)
	switch q.Action {
	case "notice-disable":
		s.NoticeAccount, s.NoticeEpoch = "", ""
		return l.statusAfter(l.setSession(s))
	case "notice-enable":
		if !q.MarkRead {
			return nil, sb.ErrDouyinNoticeMarksRead
		}
		account, creator, err := l.web.identity(ctx, path, ctx.Err)
		if err != nil {
			return nil, noticeError(err)
		}
		if account == "" || creator != s.Account {
			return nil, sb.ErrDouyinNoticeAccountChanged
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s.NoticeAccount, s.NoticeEpoch = account, rand.Text()
		return l.statusAfter(l.setSession(s))
	}
	if s.NoticeAccount == "" {
		return nil, errSession
	}
	name := "notices-" + cacheName(s.Account+"/"+s.NoticeAccount)
	var store noticeStore
	if err := l.read(name, &store); err != nil {
		return nil, err
	}
	if q.Action == "notice-list" {
		return store.view(s), nil
	}
	if !q.MarkRead {
		return nil, sb.ErrDouyinNoticeMarksRead
	}
	if q.Limit < 0 || q.Limit > sb.MaxDouyinNoticePages {
		return nil, errors.New("每批可读取 1 到 5 页，请分批继续")
	}
	req := sb.DouyinNoticeRequest{Account: s.NoticeAccount, AllowMarkRead: true, Pages: max(1, q.Limit)}
	if q.poll != nil {
		req.After = q.poll.after
	} else if q.Cursor != "" {
		if q.Cursor != store.List.Cursor || store.After.Pages < 1 {
			return nil, sb.ErrDouyinNoticeCursorChanged
		}
		req.After = store.After
	}
	// profileUse is held. Let stop, disconnect and revocation cancel a live read.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	receiver := l.auto
	l.cancelInteraction = cancel
	l.mu.Unlock()
	page, err := l.web.notices(ctx, path, req, ctx.Err)
	l.mu.Lock()
	l.cancelInteraction = nil
	if ctx.Err() != nil || s.Revision != l.session.Revision {
		return nil, errSession
	}
	if err != nil {
		return nil, noticeError(err)
	}
	if page.Account != s.NoticeAccount || page.CreatorAccount != s.Account {
		return nil, sb.ErrDouyinNoticeAccountChanged
	}
	if page.PagesRead < 1 || page.PagesRead > req.Pages {
		return nil, sb.ErrDouyinNoticeUnavailable
	}
	now := time.Now().UTC()
	result := noticeList{Updated: now, Pages: req.After.Pages + page.PagesRead, Progress: page.Progress}
	previous := store.After
	store.After = sb.DouyinNoticeCheckpoint{}
	if page.HasMore && page.Progress != "cursor_stalled" {
		if page.Next.Pages != result.Pages || page.Next.Digest == [32]byte{} {
			return nil, sb.ErrDouyinNoticeCursorChanged
		}
		store.After = page.Next
		result.Cursor = rand.Text()
	}
	entries := make(map[string]noticeEntry, len(store.List.Items))
	for _, n := range store.List.Items {
		entries[n.ID] = n
	}
	if store.Evidence == nil {
		store.Evidence = map[string]noticeEvidence{}
	}
	details := map[string][]sb.DouyinNoticeDetail{}
	for _, d := range page.Details {
		details[d.NoticeID] = append(details[d.NoticeID], d)
	}
	for _, n := range page.Items {
		if !numeric.MatchString(n.ID) || n.WorkID != "" && !numeric.MatchString(n.WorkID) {
			return nil, sb.ErrDouyinNoticeUnavailable
		}
		t := time.Unix(n.CreatedAt, 0).UTC()
		observed := n.CreatedAt <= 0 || t.Year() > 9999 || t.Year() < 1970
		if observed {
			t = now
			if prev, ok := entries[n.ID]; ok {
				t, observed = prev.Time, prev.Observed
			}
		}
		row := noticeEntry{ID: n.ID, Work: n.WorkID, Type: n.Type, Time: t, Observed: observed}
		ref := douyin.NewNotice(n, details[n.ID], page.DetailProgress, s.Account)
		old, ok := store.Evidence[n.ID]
		if ok && old.Epoch == s.NoticeEpoch {
			prev := entries[n.ID]
			a, first := old.Ref.Probe()
			b, second := ref.Probe()
			if old.Ref.DetailStatus == "conflict" || prev.Work != row.Work || prev.Type != row.Type || (!prev.Observed && !row.Observed && !prev.Time.Equal(row.Time)) ||
				first && second && (a.Target != b.Target || a.Root != "" && b.Root != "" && a.Root != b.Root || a.Parent != "" && b.Parent != "" && a.Parent != b.Parent) {
				ref = douyin.Notice{DetailStatus: "conflict"}
			}
		}
		if !ok || old.Epoch != s.NoticeEpoch || !reflect.DeepEqual(old.Ref, ref) || entries[n.ID].Observed != row.Observed {
			store.Evidence[n.ID] = noticeEvidence{Ref: ref, Version: rand.Text(), Epoch: s.NoticeEpoch}
		}
		entries[n.ID] = row
	}
	for _, n := range entries {
		result.Items = append(result.Items, n)
	}
	sort.Slice(result.Items, func(i, j int) bool {
		a, b := result.Items[i], result.Items[j]
		if a.Time.Equal(b.Time) {
			return a.ID > b.ID
		}
		return a.Time.After(b.Time)
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if q.poll != nil {
		// Keep the manual continuation independent from the automatic scan.
		a := q.poll
		a.after = sb.DouyinNoticeCheckpoint{}
		if page.Progress == "cursor_stalled" {
			return nil, sb.ErrDouyinNoticeCursorChanged
		}
		if page.HasMore && (page.MinTime <= 0 || page.MinTime > a.since) {
			a.after = store.After
		}
		store.After = previous
		result.Cursor, result.Pages, result.Progress = store.List.Cursor, store.List.Pages, store.List.Progress
	}
	store.List = result
	if e := l.save(name, store); e != nil {
		return nil, e
	}
	if l.auto != nil && receiver == l.auto {
		l.auto.enqueue(page.Items, store, now)
	}
	return store.view(s), nil
}
