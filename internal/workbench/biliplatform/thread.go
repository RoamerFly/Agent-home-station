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

func validRoot(root map[string]any, oid, kind, id string) bool {
	return biliCommentID(root, "rpid") == id && biliString(root["oid"]) == oid &&
		biliString(root["type"]) == kind && biliCommentID(root, "root") == "0"
}

func Thread(ctx context.Context, get Get, oid, kind, rootID string) (map[string]any, []map[string]any, error) {
	return thread(ctx, get, oid, kind, rootID, false)
}

// VerifiedThread checks every page before declaring an owner reply absent.
func VerifiedThread(ctx context.Context, get Get, oid, rootID string) (map[string]any, []map[string]any, error) {
	return thread(ctx, get, oid, "1", rootID, true)
}

func thread(ctx context.Context, get Get, oid, kind, rootID string, strict bool) (map[string]any, []map[string]any, error) {
	var root map[string]any
	total := -1
	rows := []map[string]any{}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		q := url.Values{"oid": {oid}, "type": {kind}, "root": {rootID}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(PageSize)}}
		data, err := get(ctx, "/x/v2/reply/reply", q)
		if err != nil {
			return nil, nil, err
		}
		rootValue, rootReturned := data["root"]
		pageRows, _ := data["replies"].([]any)
		if page == 1 && rootReturned && rootValue == nil && len(pageRows) == 0 {
			return nil, nil, ErrMissing
		}
		root = biliMap(rootValue)
		if !validRoot(root, oid, kind, rootID) {
			return nil, nil, errors.New("主评论与该视频不匹配")
		}
		if strict {
			n, err := strconv.Atoi(biliString(biliMap(data["page"])["count"]))
			if err != nil || n < 0 || total >= 0 && total != n || data["replies"] != nil && pageRows == nil {
				return nil, nil, errors.New("楼层数据已变化，请刷新评论")
			}
			if count := biliString(root["rcount"]); count != "" && count != strconv.Itoa(n) {
				return nil, nil, errors.New("楼层回复数量不符")
			}
			if len(pageRows) != min(PageSize, n-len(rows)) {
				return nil, nil, ErrIncompleteList
			}
			total = n
		}
		before := len(rows)
		for _, value := range pageRows {
			item := biliMap(value)
			id := biliCommentID(item, "rpid")
			if !biliInteger.MatchString(id) || strict && id == rootID || seen[id] || biliCommentID(item, "root") != rootID ||
				biliString(item["oid"]) != oid || biliString(item["type"]) != kind {
				if strict {
					return nil, nil, errors.New("楼层回复不匹配")
				}
				continue
			}
			seen[id] = true
			rows = append(rows, item)
		}
		count, countErr := strconv.Atoi(biliString(biliMap(data["page"])["count"]))
		if countErr == nil && page*PageSize >= count || countErr != nil && len(pageRows) < PageSize {
			if strict && len(rows) != total {
				return nil, nil, errors.New("楼层回复读取不完整")
			}
			return root, rows, nil
		}
		if before == len(rows) {
			return nil, nil, errors.New("B 站评论楼层分页未前进")
		}
	}
}
