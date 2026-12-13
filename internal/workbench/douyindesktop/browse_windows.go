package douyindesktop

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	sb "wechat-bot/internal/stationbrowser"
)

type work struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	Published    string `json:"published_at"`
	Visibility   string `json:"visibility"`
	ReviewStatus string `json:"review_status"`
	Kind         string `json:"media_type"`
	Page         int    `json:"page"`
}
type catalog struct {
	Works          []work
	Keys           []string
	Seen           map[string]bool
	More, Complete bool
}
type comment struct {
	Proof      string              `json:"proof,omitempty"`
	Receipt    *interactionReceipt `json:"interaction,omitempty"`
	ID         string              `json:"id"`
	Author     string              `json:"author"`
	Text       string              `json:"text"`
	Time       string              `json:"time"`
	HasReplies bool                `json:"has_replies"`
}
type commentPage struct {
	// Internal only. Removed before returning the page to the desktop.
	Ownership map[string]string `json:"ownership,omitempty"`
	Liked     map[string]bool   `json:"liked,omitempty"`
	Authors   map[string]string `json:"authors,omitempty"`
	Items     []comment         `json:"items"`
	Next      string            `json:"next_cursor"`
	Complete  bool              `json:"complete"`
	Synced    string            `json:"synced_at"`
}
type thread struct{ Pages map[string]commentPage }

func (c *catalog) add(page sb.DouyinCreatorWorksPage, first bool) error {
	if page.Account == "" || page.PageKey == "" {
		return errProof
	}
	if first {
		*c = catalog{Seen: map[string]bool{}}
	} else if !c.More || len(c.Keys) == 0 {
		return errPage
	}
	for _, key := range c.Keys {
		if key == page.PageKey {
			return errPage
		}
	}
	for _, id := range page.PageIDs {
		if !numeric.MatchString(id) || c.Seen[id] {
			return errPage
		}
		c.Seen[id] = true
	}
	for _, w := range page.Works {
		if w.Visibility != "公开" || w.ReviewStatus != "not_reviewing" || w.Reviewing {
			continue
		}
		if !numeric.MatchString(w.ID) {
			return errPage
		}
		kind := "unknown"
		if w.Video {
			kind = "video"
		} else if len(w.Images) > 0 {
			kind = "images"
		}
		c.Works = append(c.Works, work{w.ID, w.Title, w.Caption, w.CreatedAt, w.Visibility, w.ReviewStatus, kind, len(c.Keys)})
	}
	c.Keys = append(c.Keys, page.PageKey)
	c.More = page.HasMore
	c.Complete = page.CoverageKnown && !page.HasMore
	return nil
}
func (c *catalog) request(account string, page int) sb.DouyinCreatorWorksRequest {
	q := sb.DouyinCreatorWorksRequest{Page: page}
	if page > 0 {
		q.PreviousAccount = account
		q.PreviousPageKey = c.Keys[page-1]
	}
	return q
}
func (l *Library) liveWorks(ctx context.Context, req sb.DouyinCreatorWorksRequest) (sb.DouyinCreatorWorksPage, error) {
	page, e := l.web.works(ctx, l.profilePath(l.session.Profile), req, ctx.Err)
	if e != nil {
		switch {
		case errors.Is(e, sb.ErrCreatorWorksChanged):
			return page, errPage
		case errors.Is(e, sb.ErrCreatorWorksNextUnavailable):
			return page, sb.ErrCreatorWorksNextUnavailable
		case errors.Is(e, sb.ErrCreatorWorksAccountChanged):
			return page, errSession
		default:
			return page, errors.New("未能读取创作者中心，请检查专属窗口的登录与验证。本机记录已保留")
		}
	}
	if page.Account == "" || page.Account != l.session.Account {
		return page, errSession
	}
	if page.PageKey == "" {
		return page, errProof
	}
	return page, ctx.Err()
}
func (l *Library) browse(ctx context.Context, q request) (any, error) {
	var c catalog
	name := cacheName(l.session.Account)
	if e := l.read(name, &c); e != nil {
		return nil, e
	}
	if q.Action == "read" {
		for _, w := range c.Works {
			if w.ID == q.Work && w.Kind != "unknown" && l.session.Comments {
				return l.readComments(ctx, q, &c, w)
			}
		}
		return nil, errors.New("请先确认公开作品并授权读取评论")
	}
	if q.Action != "catalog" {
		page := 0
		if q.Action == "next" {
			if !c.More || len(c.Keys) == 0 {
				return nil, errPage
			}
			page = len(c.Keys)
		}
		data, e := l.liveWorks(ctx, c.request(l.session.Account, page))
		if e != nil {
			return nil, e
		}
		if e = c.add(data, page == 0); e != nil {
			return nil, e
		}
		if e = l.save(name, &c); e != nil {
			return nil, e
		}
		l.retirePreview()
		l.syncCovers(ctx, data)
	}
	return map[string]any{"works": l.previewRows(c), "more": c.More, "complete": c.Complete, "pages": len(c.Keys)}, nil
}

func (l *Library) threadName(id, root string) string {
	return "comments-" + cacheName(l.session.Account+"/"+id+"/"+root)
}

// A continuation must be reachable through this exact thread's cached pages.
// Successful refresh replaces only the requested page and its old suffix.
func (t thread) prefix(cursor string) (map[string]commentPage, map[string]bool, error) {
	pages := map[string]commentPage{}
	seen := map[string]bool{}
	for key := ""; key != cursor; {
		p, ok := t.Pages[key]
		if _, loop := pages[key]; !ok || loop || p.Complete || p.Next == "" {
			return nil, nil, errPage
		}
		pages[key] = p
		for _, it := range p.Items {
			seen[it.ID] = true
		}
		key = p.Next
	}
	return pages, seen, nil
}

func (l *Library) readComments(ctx context.Context, q request, c *catalog, w work) (any, error) {
	if q.Root != "" {
		var main thread
		if e := l.read(l.threadName(w.ID, ""), &main); e != nil {
			return nil, e
		}
		found := false
		for _, page := range main.Pages {
			for _, r := range page.Items {
				if r.ID == q.Root && r.HasReplies {
					found = true
				}
			}
		}
		if !found {
			return nil, errPage
		}
	}
	var t thread
	name := l.threadName(w.ID, q.Root)
	if e := l.read(name, &t); e != nil {
		return nil, e
	}
	pages, seen, e := t.prefix(q.Cursor)
	if e != nil {
		return nil, e
	}
	if q.Mode == "local" {
		if p, ok := t.Pages[q.Cursor]; ok {
			return l.withReceipts(w.ID, p)
		}
		return map[string]bool{"not_synced": true}, nil
	}
	if q.Mode != "sync" || q.Limit < 0 {
		return nil, errPage
	}
	// Recheck the public work against its author and page before any live read.
	if w.Page < 0 || w.Page >= len(c.Keys) {
		return nil, errPage
	}
	data, e := l.liveWorks(ctx, c.request(l.session.Account, w.Page))
	if e != nil {
		return nil, e
	}
	ok := false
	for _, v := range data.Works {
		if v.ID == w.ID && v.Visibility == "公开" && v.ReviewStatus == "not_reviewing" && !v.Reviewing &&
			(v.Video && w.Kind == "video" || len(v.Images) > 0 && w.Kind == "images") {
			ok = true
			break
		}
	}
	if !ok || data.PageKey != c.Keys[w.Page] {
		return nil, errPage
	}
	raw, e := l.web.comments(ctx, l.profilePath(l.session.Profile), sb.DouyinCommentsRequest{
		CreatorAccount: l.session.Account, VideoID: w.ID, Note: w.Kind == "images", RootCommentID: q.Root, Cursor: q.Cursor, Limit: q.Limit,
	}, ctx.Err)
	if e != nil {
		if errors.Is(e, sb.ErrDouyinWebLoginRequired) {
			return nil, sb.ErrDouyinWebLoginRequired
		}
		if errors.Is(e, sb.ErrDouyinCommentsCursorExpired) {
			return nil, errPage
		}
		return nil, errors.New("评论读取失败，本机记录已保留。请检查登录或稍后重试")
	}
	page := commentPage{Ownership: map[string]string{}, Liked: map[string]bool{}, Authors: map[string]string{}, Synced: time.Now().UTC().Format(time.RFC3339), Complete: raw.Complete}
	for _, row := range raw.Comments {
		if !numeric.MatchString(row.ID) || seen[row.ID] || row.ID == q.Root || row.RootCommentID != q.Root {
			return nil, errPage
		}
		seen[row.ID] = true
		item := comment{ID: row.ID, Author: row.Author, Text: row.Text, Time: row.CreatedAt, HasReplies: row.HasReplies}
		if row.AuthorID != "" {
			page.Authors[row.ID] = row.AuthorID
			if row.Ownership == "other" || row.Ownership == "self" {
				page.Ownership[row.ID] = row.Ownership
			}
			if row.AlreadyLiked {
				page.Liked[row.ID] = true
			}
			item.Proof = rand.Text()
		}
		page.Items = append(page.Items, item)
	}
	if !page.Complete {
		if len(page.Items) == 0 || raw.NextCursor != page.Items[len(page.Items)-1].ID {
			return nil, errPage
		}
		page.Next = raw.NextCursor
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	pages[q.Cursor] = page
	if e = l.save(name, thread{pages}); e != nil {
		return nil, e
	}
	return l.withReceipts(w.ID, page)
}
