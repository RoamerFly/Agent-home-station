package station

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

// The creator session's /x/v2/reply and /x/v2/reply/reply reject ps above 20.
const biliCommentPageSize = biliplatform.PageSize

func biliCommentID(row map[string]any, field string) string { return biliplatform.ID(row, field) }

func biliCommentAuthor(row map[string]any) string { return bilibili.Author(row) }

func (b *biliWorkbench) commentReader(cookie string) biliplatform.Get {
	return func(ctx context.Context, path string, q url.Values) (map[string]any, error) {
		return b.api(ctx, path, q, cookie, false)
	}
}

func validBiliThreadRoot(root map[string]any, work biliOwnContent, id string) bool {
	return biliCommentID(root, "rpid") == id && biliString(root["oid"]) == work.OID &&
		biliString(root["type"]) == work.Type && biliCommentID(root, "root") == "0"
}

func (b *biliWorkbench) creatorThread(ctx context.Context, cookie string, work biliOwnContent, rootID string) (map[string]any, []map[string]any, error) {
	return biliplatform.Thread(ctx, b.commentReader(cookie), work.OID, work.Type, rootID)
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
	threads, err := biliplatform.ReadComments(ctx, b.commentReader(cookie), work.OID)
	if err != nil {
		return nil, err
	}
	events := []creatorComment{}
	for _, thread := range threads {
		row, children := thread.Root, thread.Children
		if len(snapshots) > 0 {
			snapshots[0].add(row, children)
		}
		root := biliCommentID(row, "rpid")
		index := bilibili.IndexReplies(mid, row, children)
		if !index.Complete() {
			continue
		}
		add := func(r map[string]any) {
			id := biliCommentID(r, "rpid")
			if index.Own(id) || id == biliCommentID(r, "parent") {
				return
			}
			event := biliEvent(item.BVID, id, root, mid, r)
			event.CanReply = event.CanReply && index.Addressed(id)
			if index.Answered(id) {
				event.Reply = "accepted"
			}
			events = append(events, event)
			if targets != nil && event.CanReply && index.CanReply(id) {
				targets[id] = biliIndexedReplyTarget(mid, id, index, r)
			}
		}
		add(row)
		for _, child := range children {
			add(child)
		}
	}
	return events, nil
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
	errBiliReplyTargetParent  = bilibili.ErrParent
)

func biliCommentTargetUnavailable(err error) bool {
	return errors.Is(err, errBiliReplyTargetMissing) || biliplatform.TargetMissing(err)
}

func biliCreatorCommentTarget(mid string, in biliWorkbenchInput, root map[string]any, children []map[string]any) (map[string]any, bool, error) {
	return bilibili.IndexReplies(mid, root, children).Target(in.Target, in.Action == "reply", in.expectedMID != "", in.Message)
}
