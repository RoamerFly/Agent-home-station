package biliplatform

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
)

const PageSize = 20

var ErrMissing = errors.New("目标回复不在该评论楼层")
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
	var root map[string]any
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
		before := len(rows)
		for _, value := range pageRows {
			item := biliMap(value)
			id := biliCommentID(item, "rpid")
			if !biliInteger.MatchString(id) || seen[id] || biliCommentID(item, "root") != rootID ||
				biliString(item["oid"]) != oid || biliString(item["type"]) != kind {
				continue
			}
			seen[id] = true
			rows = append(rows, item)
		}
		count, countErr := strconv.Atoi(biliString(biliMap(data["page"])["count"]))
		if countErr == nil && page*PageSize >= count || countErr != nil && len(pageRows) < PageSize {
			return root, rows, nil
		}
		if before == len(rows) {
			return nil, nil, errors.New("B 站评论楼层分页未前进")
		}
	}
}
