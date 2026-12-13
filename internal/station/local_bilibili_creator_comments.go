package station

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"wechat-bot/internal/workbench/biliplatform"
)

// The creator session's /x/v2/reply and /x/v2/reply/reply reject ps above 20.
const biliCommentPageSize = biliplatform.PageSize

func biliCommentID(row map[string]any, field string) string {
	if value := biliString(row[field+"_str"]); value != "" {
		return value
	}
	return biliString(row[field])
}

func biliCommentAuthor(row map[string]any) string {
	if value := biliString(row["mid"]); value != "" {
		return value
	}
	return biliString(biliMap(row["member"])["mid"])
}

func biliParentIsRoot(parent, root string) bool {
	return parent == root || parent == "0" || parent == ""
}

func validBiliThreadRoot(root map[string]any, work biliOwnContent, id string) bool {
	return biliCommentID(root, "rpid") == id && biliString(root["oid"]) == work.OID &&
		biliString(root["type"]) == work.Type && biliCommentID(root, "root") == "0"
}

func (b *biliWorkbench) creatorThread(ctx context.Context, cookie string, work biliOwnContent, rootID string) (map[string]any, []map[string]any, error) {
	return biliplatform.Thread(ctx, func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
		return b.api(ctx, path, q, cookie, false)
	}, work.OID, work.Type, rootID)
}

func biliEvent(work, id, root, mid string, row map[string]any) creatorComment {
	when, _ := strconv.ParseInt(biliString(row["ctime"]), 10, 64)
	content := biliMap(row["content"])
	text := strings.TrimSpace(biliString(content["message"]))
	value := creatorComment{
		Work: work, ID: id, Root: root, Text: text,
		Mentions: biliCommentMentions(content, creatorEvidenceText(text, 3500), mid),
		Author:   biliString(biliMap(row["member"])["uname"]), Time: when, CanLike: true,
		Images: biliCommentImageURLs(biliMap(row["content"])),
	}
	value.CanReply = value.Text != "" || len(value.Images) > 0
	if biliString(row["action"]) == "1" {
		value.Like = "accepted"
	}
	return value
}

func (b *biliWorkbench) collectCreatorWork(ctx context.Context, cookie, mid string, item biliWorkItem, targets map[string]creatorReplyTarget, snapshots ...*biliBrowseComments) ([]creatorComment, error) {
	work := biliOwnContent{OID: b.catalogWork(cookie, mid, item.BVID).aid, Type: "1"}
	if !biliInteger.MatchString(work.OID) {
		var err error
		work, err = b.ownedContent(ctx, biliWorkbenchInput{Kind: "video", BVID: item.BVID}, cookie, mid)
		if err != nil {
			return nil, err
		}
	}
	if !biliInteger.MatchString(work.OID) {
		return nil, errors.New("B 站视频评论编号不可用")
	}
	events := []creatorComment{}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		query := url.Values{"oid": {work.OID}, "type": {work.Type}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(biliCommentPageSize)}, "sort": {"2"}}
		data, err := b.api(ctx, "/x/v2/reply", query, cookie, false)
		if err != nil {
			return events, err
		}
		rows, _ := data["replies"].([]any)
		known := len(seen)
		for _, value := range rows {
			row := biliMap(value)
			root := biliCommentID(row, "rpid")
			if !biliInteger.MatchString(root) || seen[root] || biliString(row["oid"]) != work.OID ||
				biliString(row["type"]) != work.Type || biliCommentID(row, "root") != "0" {
				continue
			}
			seen[root] = true
			childCount, _ := strconv.Atoi(biliString(row["rcount"]))
			var children []map[string]any
			if childCount > 0 {
				_, children, err = b.creatorThread(ctx, cookie, work, root)
				var response *biliResponseError
				if biliCommentTargetUnavailable(err) || errors.As(err, &response) && response.code == 12002 {
					continue
				}
				if err != nil {
					return events, err
				}
			}
			if len(snapshots) != 0 {
				snapshots[0].add(row, children)
			}
			appendEvent := func(event creatorComment) {
				events = append(events, event)
				if targets != nil && event.CanReply && event.Reply != "accepted" {
					in := biliWorkbenchInput{Root: root, Target: event.ID}
					if target, err := biliCreatorReplyTarget(mid, in, row, children); err == nil {
						targets[event.ID] = target
					}
				}
			}
			mine := map[string]bool{}
			replied := map[string]bool{}
			for _, child := range children {
				if biliCommentAuthor(child) == mid {
					mine[biliCommentID(child, "rpid")] = true
					replied[biliCommentID(child, "parent")] = true
				}
			}
			if author := biliCommentAuthor(row); biliInteger.MatchString(author) && author != mid {
				event := biliEvent(item.BVID, root, root, mid, row)
				if replied[root] || replied["0"] || replied[""] {
					event.Reply = "accepted"
				}
				appendEvent(event)
			}
			for _, child := range children {
				id, parent, author := biliCommentID(child, "rpid"), biliCommentID(child, "parent"), biliCommentAuthor(child)
				ownParent := mine[parent] || biliParentIsRoot(parent, root) && biliCommentAuthor(row) == mid
				if !biliInteger.MatchString(author) || author == mid || id == parent {
					continue
				}
				event := biliEvent(item.BVID, id, root, mid, child)
				event.CanReply = event.CanReply && ownParent
				if replied[id] {
					event.Reply = "accepted"
				}
				appendEvent(event)
			}
		}
		count, _ := strconv.Atoi(biliString(biliMap(data["page"])["count"]))
		if len(rows) < biliCommentPageSize || count > 0 && page*biliCommentPageSize >= count {
			return events, nil
		}
		if len(seen) == known {
			return events, fmt.Errorf("B 站作品 %s 评论分页未前进", item.BVID)
		}
	}
}

func (b *biliWorkbench) creatorCommentTarget(ctx context.Context, cookie, mid string, work biliOwnContent, in biliWorkbenchInput) (map[string]any, bool, error) {
	root, children, err := b.creatorThread(ctx, cookie, work, in.Root)
	if err != nil {
		return nil, false, err
	}
	if in.verifyCleanup != nil && in.Target == in.Root && !in.CleanupThread {
		count, _ := strconv.Atoi(biliString(root["rcount"]))
		if count > 0 || len(children) > 0 {
			return nil, false, errBiliCleanupThread
		}
	}
	return biliCreatorCommentTarget(mid, in, root, children)
}

var (
	errBiliReplyTargetMissing = biliplatform.ErrMissing
	errBiliReplyTargetParent  = errors.New("该回复没有指向本账号的直接子评论")
)

func biliCommentTargetUnavailable(err error) bool {
	var response *biliResponseError
	return errors.Is(err, errBiliReplyTargetMissing) || errors.As(err, &response) && (response.code == 12022 || response.code == 12006)
}

func biliCreatorCommentTarget(mid string, in biliWorkbenchInput, root map[string]any, children []map[string]any) (map[string]any, bool, error) {
	target := in.Target
	if target == "" {
		target = in.Root
	}
	row := root
	if target != in.Root {
		byID := make(map[string]map[string]any, len(children))
		for _, child := range children {
			byID[biliCommentID(child, "rpid")] = child
		}
		row = byID[target]
		parent := biliCommentID(row, "parent")
		if row == nil {
			return nil, false, errBiliReplyTargetMissing
		}
		if parent == target {
			return nil, false, errBiliReplyTargetParent
		}
		parentRow := byID[parent]
		if biliParentIsRoot(parent, in.Root) {
			parentRow = root
		}
		if in.Action == "reply" && in.expectedMID != "" && biliCommentAuthor(parentRow) != mid {
			return nil, false, errBiliReplyTargetParent
		}
	}
	author := biliCommentAuthor(row)
	if !biliInteger.MatchString(author) || in.expectedMID != "" && author == mid {
		return nil, false, errors.New("目标评论作者不可核对或为本账号")
	}
	for _, child := range children {
		parent := biliCommentID(child, "parent")
		if in.Action == "reply" && biliCommentAuthor(child) == mid && (parent == target || target == in.Root && biliParentIsRoot(parent, in.Root)) &&
			(in.expectedMID != "" || strings.TrimSpace(biliString(biliMap(child["content"])["message"])) == strings.TrimSpace(in.Message)) {
			return row, true, nil
		}
	}
	return row, false, nil
}
