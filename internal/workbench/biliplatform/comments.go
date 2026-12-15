package biliplatform

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"wechat-bot/internal/workbench/bilibili"
)

var (
	ErrIncompleteList = errors.New("列表不完整或已变化，请稍后刷新")
	ErrClosed         = errors.New("B 站已关闭评论区")
)

type CommentThread struct {
	Root     map[string]any
	Children []map[string]any
}

// ReadComments only returns complete video snapshots. A closed or vanished
// thread does not establish that the entire video's comments are closed.
func ReadComments(ctx context.Context, get Get, aid string) ([]CommentThread, error) {
	return ReadCommentArea(ctx, get, aid, "1")
}

// ReadCommentArea uses the outer work's verified comment ID and area type.
func ReadCommentArea(ctx context.Context, get Get, aid, kind string) ([]CommentThread, error) {
	var threads []CommentThread
	seen := map[string]bool{}
	total := -1
	aggregate := -1
	for page := 1; ; page++ {
		path, params, _, err := CommentPage(aid, kind, "comments", "", "", page, PageSize)
		if err != nil {
			return nil, err
		}
		data, err := get(ctx, path, params)
		if err != nil {
			return nil, err
		}
		meta := biliMap(data["page"])
		n, err := strconv.Atoi(biliString(meta["count"]))
		all := -1
		if raw, present := meta["acount"]; present {
			var parseErr error
			all, parseErr = strconv.Atoi(biliString(raw))
			if parseErr != nil || all < n {
				return nil, ErrIncompleteList
			}
		}
		rows, ok := data["replies"].([]any)
		if err != nil || n < 0 || total >= 0 && n != total || !ok && data["replies"] != nil {
			return nil, ErrIncompleteList
		}
		total = n
		if !matches(meta, "num", strconv.Itoa(page)) || page > 1 && all != aggregate || len(rows) > min(PageSize, total-len(threads)) {
			return nil, ErrIncompleteList
		}
		aggregate = all
		if _, present := data["replies"]; !present && total > len(threads) {
			return nil, ErrIncompleteList
		}
		for _, value := range rows {
			row := biliMap(value)
			root := ID(row, "rpid")
			count, e := strconv.Atoi(biliString(row["rcount"]))
			if !biliInteger.MatchString(root) || seen[root] || !ValidRoot(row, aid, kind, root) || e != nil || count < 0 {
				return nil, ErrIncompleteList
			}
			seen[root] = true
			thread := CommentThread{Root: row}
			if count > 0 {
				live, replies, e := Thread(ctx, get, aid, kind, root)
				if CommentsClosed(e) || errors.Is(e, ErrClosed) {
					return nil, ErrIncompleteList
				}
				if e != nil {
					return nil, e
				}
				if len(replies) != count || bilibili.Author(live) != bilibili.Author(row) {
					return nil, ErrIncompleteList
				}
				for _, child := range replies {
					id := ID(child, "rpid")
					if seen[id] {
						return nil, ErrIncompleteList
					}
					seen[id] = true
				}
				thread.Children = replies
			}
			threads = append(threads, thread)
		}
		// /x/v2/reply paginates roots, but count can include every floor.
		// Count only the distinct, fully verified replies fetched above, never
		// inline previews. A full page may still have a next page of roots.
		if len(threads) == total || len(rows) < PageSize {
			// Without a separately reported aggregate, do not let replies
			// compensate for missing roots in a legacy root-only result.
			if len(threads) != total && (aggregate < 0 || len(seen) != total) {
				return nil, ErrIncompleteList
			}
			if aggregate >= 0 && aggregate != len(seen) {
				return nil, ErrIncompleteList
			}
			return threads, nil
		}
	}
}

func CommentPage(oid, kind, action, root, order string, page, size int) (string, url.Values, int, error) {
	if page == 0 {
		page = 1
	}
	if size == 0 {
		size = PageSize
	}
	if page < 1 || size < 1 || size > PageSize {
		return "", nil, 0, errors.New("页码需大于0，B站评论每页支持1至20条")
	}
	sort := "2" // Retain the old ordering for callers that did not choose one.
	switch order {
	case "":
	case "hot":
		sort = "1"
	case "time":
		sort = "0"
	default:
		return "", nil, 0, errors.New("评论排序需选择热度或时间")
	}
	q := url.Values{"oid": {oid}, "type": {kind}, "pn": {fmt.Sprint(page)}, "ps": {fmt.Sprint(size)}, "sort": {sort}}
	path := "/x/v2/reply"
	if action == "thread" {
		if !biliInteger.MatchString(root) {
			return "", nil, 0, errors.New("楼中楼需要主评论编号，每页最多20条")
		}
		q.Set("root", root)
		path += "/reply"
	}
	return path, q, page, nil
}
