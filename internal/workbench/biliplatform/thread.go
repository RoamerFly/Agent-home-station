package biliplatform

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"

	"wechat-bot/internal/workbench/bilibili"
)

const PageSize = 20

var ErrMissing = bilibili.ErrMissing
var biliInteger = regexp.MustCompile("^[1-9][0-9]*$")

func biliCommentID(row map[string]any, field string) string {
	if value := biliString(row[field+"_str"]); value != "" {
		return value
	}
	return biliString(row[field])
}

// ValidRoot rejects inconsistent string and numeric IDs in the same row.
func ValidRoot(root map[string]any, oid, kind, id string) bool {
	return commentBelongs(root, oid, kind, id, "0")
}

func commentBelongs(row map[string]any, oid, kind, id, root string) bool {
	return biliInteger.MatchString(id) && biliCommentID(row, "rpid") == id && matches(row, "rpid", id) &&
		biliCommentID(row, "root") == root && matches(row, "root", root) &&
		biliString(row["oid"]) == oid && matches(row, "oid", oid) && biliString(row["type"]) == kind && matches(row, "type", kind)
}

// VerifiedThread is the video entry point. Dynamic posts keep their own
// wrapper ID and comment type when they go through Thread.
func VerifiedThread(ctx context.Context, get Get, oid, rootID string) (map[string]any, []map[string]any, error) {
	return Thread(ctx, get, oid, "1", rootID)
}

// Thread returns only a complete floor. A partial read cannot prove that a
// reply is absent, that a conversation is unanswered or that deletion is safe.
func Thread(ctx context.Context, get Get, oid, kind, rootID string) (map[string]any, []map[string]any, error) {
	var root map[string]any
	total := -1
	rows := []map[string]any{}
	seen := map[string]bool{rootID: true}
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		q := url.Values{"oid": {oid}, "type": {kind}, "root": {rootID}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(PageSize)}}
		data, err := get(ctx, "/x/v2/reply/reply", q)
		if err != nil {
			if page > 1 && (TargetMissing(err) || errors.Is(err, ErrMissing)) {
				return nil, nil, ErrIncompleteList
			}
			return nil, nil, err
		}
		value, returned := data["root"]
		items, ok := data["replies"].([]any)
		if !ok && data["replies"] != nil {
			return nil, nil, ErrIncompleteList
		}
		meta := biliMap(data["page"])
		n, err := strconv.Atoi(biliString(meta["count"]))
		if value == nil {
			if page == 1 && returned && len(items) == 0 && err == nil && n == 0 {
				return nil, nil, ErrMissing
			}
			return nil, nil, ErrIncompleteList
		}
		live := biliMap(value)
		if !ValidRoot(live, oid, kind, rootID) {
			return nil, nil, errors.New("主评论与当前作品不匹配，请刷新评论")
		}
		if err != nil || n < 0 || total >= 0 && n != total || !matches(meta, "num", strconv.Itoa(page)) ||
			!matches(live, "rcount", strconv.Itoa(n)) || len(items) != min(PageSize, n-len(rows)) {
			return nil, nil, ErrIncompleteList
		}
		if page > 1 && bilibili.Author(live) != bilibili.Author(root) {
			return nil, nil, ErrIncompleteList
		}
		total, root = n, live
		for _, value := range items {
			row := biliMap(value)
			id := biliCommentID(row, "rpid")
			if seen[id] || !commentBelongs(row, oid, kind, id, rootID) || !matches(row, "parent", biliCommentID(row, "parent")) {
				return nil, nil, ErrIncompleteList
			}
			seen[id] = true
			rows = append(rows, row)
		}
		if len(rows) == total {
			return root, rows, nil
		}
	}
}
