package station

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"wechat-bot/internal/stationbrowser"
)

func TestCreatorDouyinCommentsRouteKeepsExactThreadAndReusesLikeReceipt(t *testing.T) {
	f, m := newLocalDouyinWebFixture(t)
	initializeDouyinWeb(t, f)
	var view map[string]any
	update := func(action string, options map[string]any) {
		options["action"], options["revision"] = action, view["revision"]
		if view == nil {
			options["revision"] = 0
		}
		code, result := f.request(http.MethodPost, localDouyinWebRoute, options, true)
		if code != 200 {
			t.Fatalf("%s: %d %v", action, code, result)
		}
		view = result
	}
	update("begin", map[string]any{"approve_profile": true})
	update("confirm", map[string]any{"attempt_id": view["attempt_id"]})
	update("set_works", map[string]any{"allow_works": true})
	update("set_read", map[string]any{"allow_read": true, "read_scope": "home_and_videos", "allow_comments": true})

	const work, private = "7391234567890123457", "7391234567890123461"
	const root, child = "7391234567890123458", "7391234567890123459"
	identity, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := m.noticeState(identity.FishID)
	if err != nil {
		t.Fatal(err)
	}
	p := &localDouyinWebObservation{home: m.home}
	access := p.access(identity.FishID, identity.LocalOwner.ID, record, localDouyinWebView{})
	catalog := stationbrowser.DouyinCreatorWorksPage{Account: localCheckpointKey("synthetic-creator"), PageKey: "fixture", CoverageKnown: true,
		Works: []stationbrowser.DouyinCreatorWork{
			{ID: work, Title: "公开合成作品", Visibility: "公开", Video: true},
			{ID: private, Title: "私密合成作品", Visibility: "仅自己可见", Video: true},
		}}
	if err := p.admitCreatorAccount(t.Context(), access, catalog.Account); err != nil {
		t.Fatal(err)
	}
	if err := m.captureWorksCatalog(t.Context(), access, localCreatorWorksCursor{}, catalog, catalog.Works, len(catalog.Works)); err != nil {
		t.Fatal(err)
	}
	m.readWorks = func(_ context.Context, _ string, _ stationbrowser.DouyinCreatorWorksRequest, check func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
		return catalog, check()
	}
	reads := 0
	m.readComments = func(_ context.Context, _ string, in stationbrowser.DouyinCommentsRequest, check func() error) (stationbrowser.DouyinCommentPage, error) {
		reads++
		if in.VideoID != work || in.RootCommentID != "" && in.RootCommentID != root || in.Limit != 20 {
			t.Fatalf("unexpected comments request: %+v", in)
		}
		row := stationbrowser.DouyinComment{ID: root, AuthorID: "fixture-main", Text: "合成主评论", HasReplies: true}
		if in.RootCommentID != "" {
			row = stationbrowser.DouyinComment{ID: child, RootCommentID: root, AuthorID: "fixture-reply", Text: "合成楼中楼"}
		}
		return stationbrowser.DouyinCommentPage{Complete: true, Comments: []stationbrowser.DouyinComment{row}}, check()
	}
	writes := 0
	m.commentLike = func(ctx context.Context, _ string, in stationbrowser.DouyinCommentLikeRequest, check func() error) (stationbrowser.DouyinCommentLikeResult, error) {
		if in.CommentID != child || in.RootCommentID != root {
			t.Fatalf("incorrect like target: %+v", in)
		}
		if err := check(); err != nil {
			return stationbrowser.DouyinCommentLikeResult{}, err
		}
		if err := in.BeforeSubmit(ctx); err != nil {
			return stationbrowser.DouyinCommentLikeResult{}, err
		}
		writes++
		return stationbrowser.DouyinCommentLikeResult{State: "applied", Code: "applied", Submitted: true}, nil
	}
	const path = "/api/local/apps/douyin/workbench/comments"
	for _, in := range []struct{ root, want string }{{"", root}, {root, child}} {
		code, out := f.request(http.MethodPost, path, map[string]any{"action": "read", "work_id": work, "root_id": in.root, "cache_mode": "sync"}, true)
		rows, _ := out["items"].([]any)
		if code != 200 || len(rows) != 1 || rows[0].(map[string]any)["id"] != in.want || rows[0].(map[string]any)["has_replies"] != (in.root == "") {
			t.Fatalf("incorrect thread read: %d %v", code, out)
		}
	}
	if code, out := f.request(http.MethodPost, path, map[string]any{"action": "read", "work_id": private}, true); code != 409 {
		t.Fatalf("private work accessible through public comments: %d %v", code, out)
	}
	input := map[string]any{"action": "like", "work_id": work, "root_id": root, "comment_id": child}
	for i := 0; i < 2; i++ {
		if code, out := f.request(http.MethodPost, path, input, true); code != 200 || out["state"] != "accepted" || writes != 1 {
			t.Fatalf("missing or duplicate like receipt: %d %v writes=%d", code, out, writes)
		}
	}
	beforeCache := reads
	for _, id := range []string{"", root} {
		code, out := f.request(http.MethodPost, path, map[string]any{"action": "read", "work_id": work, "root_id": id, "cache_mode": "local"}, true)
		rows, _ := out["items"].([]any)
		if code != 200 || len(rows) != 1 || reads != beforeCache || rows[0].(map[string]any)["liked"] != (id == root) {
			t.Fatalf("local cache reopened the page or lost the like receipt: %d %v reads=%d", code, out, reads)
		}
	}
	if m.coord != nil {
		// A separate desktop explicitly cancelled the like and replied. The old
		// SQLite receipt must not hide that cancellation or cause a second reply.
		lease, e := m.coord.Acquire(catalog.Account, work)
		if e != nil {
			t.Fatal(e)
		}
		receipt := lease.Get(child)
		if receipt.Like != "liked" {
			t.Fatal(receipt)
		}
		receipt.Like, receipt.ManualUnlike, receipt.Version = "unliked", true, ""
		receipt.Reply, receipt.ReplyID = "accepted", "987"
		if e := lease.Put(child, receipt); e != nil {
			t.Fatal(e)
		}
		lease.Close()
		code, out := f.request(http.MethodPost, path, map[string]any{"action": "read", "work_id": work, "root_id": root, "cache_mode": "local"}, true)
		if code != 200 {
			t.Fatal(code, out)
		}
		row := out["items"].([]any)[0].(map[string]any)
		if row["liked"] != false || row["interaction"].(map[string]any)["reply_id"] != "987" {
			t.Fatal(row)
		}
		if code, out := f.request(http.MethodPost, path, input, true); code != 200 || out["state"] != "accepted" || writes != 2 {
			t.Fatal(code, out, writes)
		}
		records, e := m.coord.Read(catalog.Account, work)
		if e != nil || records[child].ManualUnlike || records[child].ReplyID != "987" {
			t.Fatal(e, records)
		}
	}
	m.readComments = func(context.Context, string, stationbrowser.DouyinCommentsRequest, func() error) (stationbrowser.DouyinCommentPage, error) {
		return stationbrowser.DouyinCommentPage{}, stationbrowser.ErrDouyinWebLoginRequired
	}
	if code, out := f.request(http.MethodPost, path, map[string]any{"action": "read", "work_id": work}, true); code != 409 ||
		out["code"] != "douyin_video_login_required" || !strings.Contains(out["error"].(string), "网页验证") {
		t.Fatalf("web verification stage not reported: %d %v", code, out)
	}
}
