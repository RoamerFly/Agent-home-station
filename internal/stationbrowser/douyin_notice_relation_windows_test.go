package stationbrowser

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDouyinNoticeRelationNoteRoute(t *testing.T) {
	const target = "https://www.douyin.com/note/200"
	f := newCommentCaptureFixture(`{"status_code":0,"comments":[{"aweme_id":"200","cid":"400","reply_id":"0","reply_to_reply_id":"0","user":{"uid":"900"},"text":"图文评论"}],"has_more":false}`)
	f.pageURL = target
	f.requestURL = "https://www.douyin.com/aweme/v1/web/comment/list/?aweme_id=200"
	q := DouyinCommentRelationRequest{WorkID: "200", TargetID: "400", Note: true}
	for _, u := range []string{"https://www.douyin.com/video/200", "https://www.douyin.com/note/201", "https://www.douyin.com/note/200?other=1"} {
		if _, e := readDouyinCommentRelationTargetSession(t.Context(), f, u, q, t.Context().Err); e == nil {
			t.Fatal("wrong route", u)
		}
	}
	row, e := readDouyinCommentRelationTargetSession(t.Context(), f, target, q, t.Context().Err)
	if e != nil || f.bodyCalls != 1 || row.CID != "400" || row.Text != "图文评论" {
		t.Fatal(row, e)
	}
	capture := douyinCommentCaptureRequest{WorkID: "200", FrameID: "frame", Note: true}
	if ok, _ := allowDouyinCommentCaptureRequest(capture, "frame", "Document", target, "GET"); !ok {
		t.Fatal("note rejected")
	}
	if ok, _ := allowDouyinCommentCaptureRequest(capture, "frame", "Document", "https://www.douyin.com/video/200", "GET"); ok {
		t.Fatal("mismatched route")
	}
}

type relationPanelFixture struct {
	*commentCaptureFixture
	panel, threads int
}

func (f *relationPanelFixture) Call(ctx context.Context, sid, method string, params, out any) error {
	switch method {
	case "Page.navigate":
		putReaderResult(out, map[string]any{"frameId": "frame-1", "loaderId": "loader-1"})
		for _, id := range []string{"render-main", "duplicate-main"} {
			f.events <- commentCaptureEvent("Fetch.requestPaused", "session-1", map[string]any{
				"requestId": id, "networkId": id, "frameId": "frame-1", "resourceType": "Fetch",
				"request": map[string]any{"url": "https://www.douyin.com/aweme/v1/web/comment/list/?aweme_id=200", "method": "GET"},
			})
		}
		return nil
	case "Runtime.evaluate":
		expr := params.(map[string]any)["expression"].(string)
		if strings.Contains(expr, "feed-comment-icon") {
			f.panel++
			putReaderResult(out, map[string]any{"result": map[string]any{"type": "boolean", "value": true}})
			return nil
		}
		if strings.Contains(expr, "comment-replies-more") {
			f.threads++
			commentCaptureEvents(f.commentCaptureFixture, "https://www.douyin.com/aweme/v1/web/comment/list/reply/?item_id=200&comment_id=400", "frame-1", "session-1")
			putReaderResult(out, map[string]any{"result": map[string]any{"type": "boolean", "value": true}})
			return nil
		}
	}
	return f.commentCaptureFixture.Call(ctx, sid, method, params, out)
}
func TestDouyinNoticeRelationExpandsExactRoot(t *testing.T) {
	f := &relationPanelFixture{commentCaptureFixture: newCommentCaptureFixture(`{"status_code":0,"comments":[{"aweme_id":"200","cid":"600","reply_id":"400","reply_to_reply_id":"500","user":{"uid":"902"},"text":"回复"}],"has_more":0}`)}
	f.pageURL = "https://www.douyin.com/note/200"
	q := DouyinCommentRelationRequest{WorkID: "200", TargetID: "600", RootID: "400", Note: true, ExpandRoot: true}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	row, e := readDouyinCommentRelationTargetSession(ctx, f, f.pageURL, q, ctx.Err)
	if e != nil || row.CID != "600" || row.ReplyID != "400" || row.ReplyToReplyID != "500" || f.bodyCalls != 1 || f.panel != 1 || f.threads != 1 ||
		len(f.continued) != 2 || f.continued[0] != "render-main" || len(f.blocked) != 1 || f.blocked[0] != "duplicate-main" {
		t.Fatal(row, e, f)
	}
}
