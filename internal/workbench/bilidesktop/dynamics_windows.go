package bilidesktop

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

// The UI holds a continuation ticket. Platform offsets stay in the encrypted
// account cache and only advance with a successfully saved page.
type dynamicCatalog struct {
	Items          []biliplatform.WorkItem
	Cursor, Offset string
	Seen           map[string]bool
}

func (c dynamicCatalog) next(ctx context.Context, get biliplatform.Get, mid string) (dynamicCatalog, error) {
	page, err := biliplatform.Dynamics(ctx, get, mid, c.Offset)
	if err != nil {
		return c, err
	}
	items := page["items"].([]biliplatform.WorkItem)
	offset := str(page["next_cursor"])
	c.Cursor = ""
	if page["has_more"] == true {
		if c.Seen[offset] {
			return c, biliplatform.ErrIncompleteList
		}
		if c.Seen == nil {
			c.Seen = map[string]bool{}
		}
		c.Seen[offset] = true
		c.Cursor = rand.Text()
		c.Offset = offset
	}
	ids := map[string]bool{}
	for _, item := range c.Items {
		ids[item.ID] = true
	}
	for _, item := range items {
		if !ids[item.ID] {
			c.Items = append(c.Items, item)
		}
	}
	return c, nil
}

func (l *Library) browseDynamics(ctx context.Context, db *sql.DB, a account, q query) (map[string]any, error) {
	if q.Work != "" || q.Note != nil || q.Cursor != "" && (q.Action != "works" || q.Cache != "sync") {
		return nil, errChanged
	}
	var catalog dynamicCatalog
	at, err := l.cache(ctx, db, a.MID, "dynamics", "", &catalog, false)
	if err != nil {
		return nil, err
	}
	if q.Action == "works" {
		if q.DynamicID != "" {
			return nil, errChanged
		}
		out := map[string]any{"account_mid": a.MID}
		if q.Cache == "sync" {
			var next dynamicCatalog
			if q.Cursor != "" {
				if q.Cursor != catalog.Cursor {
					return nil, errors.New("动态列表已在另一窗口更新，请重新打开动态列表")
				}
				next = catalog
			}
			e := l.refresh(ctx, a, func(get biliplatform.Get, _ map[string]any) error {
				var err error
				next, err = next.next(ctx, get, a.MID)
				return err
			})
			if e != nil {
				out["sync_warning"] = warning(at, e)
			} else {
				catalog = next
				at, err = l.cache(ctx, db, a.MID, "dynamics", "", catalog, true)
				if err != nil {
					return nil, err
				}
			}
		}
		out["items"], out["next_cursor"], out["synced_at"], out["not_synced"] = catalog.Items, catalog.Cursor, at, at == 0
		return out, nil
	}
	for _, item := range catalog.Items {
		if item.DynamicID != q.DynamicID || q.DynamicID == "" {
			continue
		}
		switch q.Action {
		case "detail":
			return l.dynamicDetail(ctx, db, a, item, q.Cache == "sync")
		case "comments", "thread":
			view := bilibili.Query{Root: q.Root, Sort: q.Sort, Page: q.Page, PageSize: q.Size}
			if view.Validate() != nil || (q.Action == "thread") != (q.Root != "") {
				return nil, errors.New("请选择有效的评论页")
			}
			item.ID = bilibili.DynamicWork(item.DynamicID)
			return l.comments(ctx, db, a, work{WorkItem: item}, view, q.Cache == "sync")
		}
		break
	}
	return nil, errors.New("请从本机已同步的本人动态中选择")
}

type dynamicDetail struct {
	Item biliplatform.WorkItem
	Keys []string
}

func (l *Library) dynamicDetail(ctx context.Context, db *sql.DB, a account, item biliplatform.WorkItem, sync bool) (map[string]any, error) {
	key := "post-" + item.DynamicID
	detail := dynamicDetail{Item: item}
	if sync {
		err := l.refresh(ctx, a, func(get biliplatform.Get, _ map[string]any) error {
			post, e := biliplatform.OwnedDynamic(ctx, get, a.MID, item.DynamicID)
			if e != nil {
				return e
			}
			sources, e := biliplatform.DynamicPictures(post.Data)
			if e != nil {
				return e
			}
			fresh := biliplatform.DynamicItem(post.Data)
			if fresh.Published == "" {
				fresh.Published = item.Published
			}
			if len(sources) == 0 && fresh.Text == "" && fresh.Title == "动态 "+fresh.ID {
				return errors.New("未取得动态正文，已保留本机内容")
			}
			for _, source := range sources {
				hash := l.storePicture(ctx, db, a, key, source)
				if hash == "" {
					return errors.New("动态配图未读完，已保留本机内容")
				}
				detail.Keys = append(detail.Keys, hash)
			}
			detail.Item = fresh
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	at, err := l.cache(ctx, db, a.MID, "dynamic-detail", key, &detail, sync)
	if err != nil {
		return nil, err
	}
	urls := l.pictureLinks(a, key, at, map[string]any{"image_keys": strings.Join(detail.Keys, "\n")})
	return map[string]any{"account_mid": a.MID, "item": detail.Item, "images": urls, "synced_at": at}, nil
}
