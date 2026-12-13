package douyindesktop

import (
	"context"
	"crypto/rand"
	"errors"
	"sort"
	"time"

	sb "wechat-bot/internal/stationbrowser"
)

// Store metadata only. Rendered text and candidate IDs cannot prove a
// comment's parent or establish the target of a reply.
type noticeEntry struct {
	ID       string    `json:"id"`
	Work     string    `json:"work_id"`
	Type     int       `json:"type"`
	Time     time.Time `json:"time"`
	Observed bool      `json:"observed"`
}
type noticeList struct {
	Items    []noticeEntry `json:"items"`
	Cursor   string        `json:"cursor"`
	Pages    int           `json:"pages"`
	Progress string        `json:"progress"`
	Updated  time.Time     `json:"updated"`
}
type noticeStore struct {
	List  noticeList
	After sb.DouyinNoticeCheckpoint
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
		s.NoticeAccount = ""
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
		s.NoticeAccount = account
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
		return store.List, nil
	}
	if !q.MarkRead {
		return nil, sb.ErrDouyinNoticeMarksRead
	}
	if q.Limit < 0 || q.Limit > sb.MaxDouyinNoticePages {
		return nil, errors.New("每批可读取 1 到 5 页，请分批继续")
	}
	req := sb.DouyinNoticeRequest{Account: s.NoticeAccount, AllowMarkRead: true, Pages: max(1, q.Limit)}
	if q.Cursor != "" {
		if q.Cursor != store.List.Cursor || store.After.Pages < 1 {
			return nil, sb.ErrDouyinNoticeCursorChanged
		}
		req.After = store.After
	}
	page, err := l.web.notices(ctx, path, req, ctx.Err)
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
		entries[n.ID] = noticeEntry{n.ID, n.WorkID, n.Type, t, observed}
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
	store.List = result
	return result, l.save(name, store)
}
