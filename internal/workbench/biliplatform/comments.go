package biliplatform

import (
	"context"
	"errors"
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
	for page := 1; ; page++ {
		data, err := get(ctx, "/x/v2/reply", url.Values{"oid": {aid}, "type": {kind}, "sort": {"2"}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(PageSize)}})
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(biliString(biliMap(data["page"])["count"]))
		rows, ok := data["replies"].([]any)
		if err != nil || n < 0 || total >= 0 && n != total || !ok && data["replies"] != nil {
			return nil, ErrIncompleteList
		}
		total = n
		if len(rows) != min(PageSize, total-len(threads)) {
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
		if len(threads) == total {
			return threads, nil
		}
	}
}
