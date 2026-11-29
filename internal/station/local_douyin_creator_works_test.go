package station

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	douyinapp "wechat-bot/connected-apps/douyin/adapter"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
)

func TestLocalDouyinCreatorWorksSeparateGrantListDetailsAndRevocation(t *testing.T) {
	f, manager := newLocalDouyinWebFixture(t)
	initializeDouyinWeb(t, f)
	_, view := f.request("POST", localDouyinWebRoute, map[string]any{"action": "begin", "revision": 0, "approve_profile": true}, true)
	_, view = f.request("POST", localDouyinWebRoute, map[string]any{"action": "confirm", "revision": view["revision"], "attempt_id": view["attempt_id"]}, true)
	if view["read_enabled"] != true || view["works_enabled"] != true || view["comments_enabled"] != true {
		t.Fatalf("login confirmation must retain read-only defaults: %v", view)
	}
	// This test checks a separately re-enabled works grant. First construct
	// that explicitly revoked state; normal login defaults stay read-only on.
	for _, input := range []map[string]any{
		{"action": "set_works", "allow_works": false},
		{"action": "set_read", "allow_read": false},
	} {
		input["revision"] = view["revision"]
		code, next := f.request("POST", localDouyinWebRoute, input, true)
		if code != 200 {
			t.Fatalf("prepare revoked read scope: %d %v", code, next)
		}
		view = next
	}
	manager.readWorks = func(_ context.Context, _ string, in stationbrowser.DouyinCreatorWorksRequest, authorize func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
		if err := authorize(); err != nil {
			return stationbrowser.DouyinCreatorWorksPage{}, err
		}
		if in.Page == 1 {
			if in.PreviousAccount != "account-proof" || in.PreviousPageKey != "first-proof" {
				t.Errorf("lost page binding: %+v", in)
			}
			return stationbrowser.DouyinCreatorWorksPage{Account: "account-proof", PageKey: "second-proof", CoverageKnown: true, Works: []stationbrowser.DouyinCreatorWork{
				{ID: "7391234567890123458", Title: "第二页", Visibility: "公开"},
			}}, nil
		}
		return stationbrowser.DouyinCreatorWorksPage{Account: "account-proof", PageKey: "first-proof", CoverageKnown: true, HasMore: true, Works: []stationbrowser.DouyinCreatorWork{
			{ID: "7391234567890123456", Title: "私密合成作品", Caption: "私密正文只在详细读取返回", Visibility: "仅自己可见"},
			{ID: "7391234567890123457", Title: "另一个作品", Visibility: "公开", Video: true},
		}}, nil
	}
	const path = "/api/local/apps/observation"
	list := map[string]any{"app_id": "douyin", "connection_id": douyinapp.WebReadConnectionID, "content_id": douyinapp.WebWorksContentID, "field": "account_works", "limit": 1}
	if code, _ := f.request("POST", path, list, true); code != 403 {
		t.Fatalf("list exposed before authorization: %d", code)
	}
	code, view := f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_works", "revision": view["revision"], "allow_works": true}, true)
	if code != 200 || view["works_enabled"] != true || view["read_enabled"] != false || view["publish_enabled"] != false {
		t.Fatalf("works changed unrelated grants: %d %v", code, view)
	}
	code, targets := f.request(http.MethodGet, path+"?app_id=douyin", nil, false)
	items := localAppObservationItems(targets)
	if code != 200 || len(items) != 1 || items[0].(map[string]any)["content_id"] != douyinapp.WebWorksContentID {
		t.Fatalf("works discovery: %d %v", code, targets)
	}
	code, result := f.request("POST", path, list, true)
	if code != 200 || result["complete"] != false || len(result["chunks"].([]any)) != 1 {
		t.Fatalf("works first page: %d %v", code, result)
	}
	code, catalog := f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false)
	if code != 200 || catalog["account_id"] != "account-proof" || catalog["coverage"].(map[string]any)["state"] != "partial" ||
		len(catalog["works"].([]any)) != 1 || catalog["works"].([]any)[0].(map[string]any)["description"] != "私密正文只在详细读取返回" {
		t.Fatalf("private creator catalog first page: %d %v", code, catalog)
	}
	identity, err := f.handler.home.identity.Read()
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDouyinWorksCatalog(t.Context(), f.handler.home, identity.FishID, true)
	if err != nil {
		t.Fatal(err)
	}
	coverBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/7s8AAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO staging_covers(id,mime,data) VALUES(?,?,?)", "7391234567890123456", "image/png", coverBytes); err != nil {
		t.Fatal(err)
	}
	db.Close()
	code, catalog = f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false)
	coverURL, _ := catalog["works"].([]any)[0].(map[string]any)["cover_url"].(string)
	if code != 200 || coverURL != "/api/local/apps/douyin/works/cover/7391234567890123456" ||
		catalog["coverage"].(map[string]any)["cover_loaded"] != float64(1) {
		t.Fatalf("local cover absent: %d %v", code, catalog)
	}
	response, err := f.client.Get(f.server.URL + coverURL)
	if err != nil {
		t.Fatal(err)
	}
	served, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || response.Header.Get("Content-Type") != "image/png" ||
		string(served) != string(coverBytes) {
		t.Fatalf("owner cover route: %d %s %v", response.StatusCode, response.Header.Get("Content-Type"), err)
	}
	row := result["chunks"].([]any)[0].(map[string]any)
	if strings.Contains(row["text"].(string), "私密正文") {
		t.Fatal("list exposed detailed body")
	}
	detail := map[string]any{"app_id": "douyin", "connection_id": douyinapp.WebReadConnectionID, "content_id": row["follow_up_content_id"], "field": "page_text"}
	code, details := f.request("POST", path, detail, true)
	if code != 200 || !strings.Contains(details["chunks"].([]any)[0].(map[string]any)["text"].(string), "私密正文") {
		t.Fatalf("bound work detail: %d %v", code, details)
	}
	detail["field"] = "visual"
	if code, _ := f.request("POST", path, detail, true); code != 403 {
		t.Fatalf("works granted visual: %d", code)
	}
	if code, second := f.request("POST", path, list, true); code != 200 || second["chunks"].([]any)[0].(map[string]any)["source_id"] != "7391234567890123457" {
		t.Fatalf("local continuation: %d %v", code, second)
	}
	if code, third := f.request("POST", path, list, true); code != 200 || third["chunks"].([]any)[0].(map[string]any)["source_id"] != "7391234567890123458" || third["complete"] != true {
		t.Fatalf("platform continuation: %d %v", code, third)
	}
	code, catalog = f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false)
	if code != 200 || catalog["coverage"].(map[string]any)["state"] != "complete" ||
		catalog["coverage"].(map[string]any)["loaded"] != float64(3) || len(catalog["works"].([]any)) != 3 {
		t.Fatalf("completed creator catalog: %d %v", code, catalog)
	}
	manager.readWorks = func(_ context.Context, _ string, in stationbrowser.DouyinCreatorWorksRequest, authorize func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
		if err := authorize(); err != nil {
			return stationbrowser.DouyinCreatorWorksPage{}, err
		}
		if in.Page > 0 {
			return stationbrowser.DouyinCreatorWorksPage{}, stationbrowser.ErrCreatorWorksUnavailable
		}
		return stationbrowser.DouyinCreatorWorksPage{Account: "account-proof", PageKey: "refresh-first", CoverageKnown: true, HasMore: true,
			Works: []stationbrowser.DouyinCreatorWork{{ID: "7391234567890123459", Title: "刷新中的新作品", Visibility: "公开"}}}, nil
	}
	list["refresh"] = true
	if code, refreshed := f.request("POST", path, list, true); code != 200 || refreshed["complete"] != false {
		t.Fatalf("refresh first page: %d %v", code, refreshed)
	}
	code, catalog = f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false)
	coverage := catalog["coverage"].(map[string]any)
	if code != 200 || coverage["state"] != "partial" || coverage["previous_complete"] != true ||
		coverage["sync_loaded"] != float64(1) || len(catalog["works"].([]any)) != 3 {
		t.Fatalf("refresh replaced previous complete catalog early: %d %v", code, catalog)
	}
	list["refresh"] = false
	if code, _ := f.request("POST", path, list, true); code == 200 {
		t.Fatal("synthetic next page should fail")
	}
	if code, afterFailure := f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false); code != 200 || len(afterFailure["works"].([]any)) != 3 {
		t.Fatalf("failed refresh discarded complete catalog: %d %v", code, afterFailure)
	}
	if code, _ := f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_works", "revision": view["revision"], "allow_works": false}, true); code != 200 {
		t.Fatalf("revoke works: %d", code)
	}
	if code, _ := f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false); code != http.StatusForbidden {
		t.Fatalf("revoked creator catalog was readable: %d", code)
	}
	if code, _ := f.request(http.MethodGet, coverURL, nil, false); code != http.StatusForbidden {
		t.Fatalf("revoked creator cover was readable: %d", code)
	}
	detail["field"] = "page_text"
	if code, _ := f.request("POST", path, detail, true); code != 403 {
		t.Fatalf("revoked detail: %d", code)
	}
}

func TestLocalDouyinCreatorWorksUnknownPaginationDoesNotClaimComplete(t *testing.T) {
	f, manager := newLocalDouyinWebFixture(t)
	initializeDouyinWeb(t, f)
	_, view := f.request("POST", localDouyinWebRoute, map[string]any{"action": "begin", "revision": 0, "approve_profile": true}, true)
	_, view = f.request("POST", localDouyinWebRoute, map[string]any{"action": "confirm", "revision": view["revision"], "attempt_id": view["attempt_id"]}, true)
	manager.readWorks = func(_ context.Context, _ string, _ stationbrowser.DouyinCreatorWorksRequest, authorize func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
		if err := authorize(); err != nil {
			return stationbrowser.DouyinCreatorWorksPage{}, err
		}
		return stationbrowser.DouyinCreatorWorksPage{Account: "unknown-page-account", PageKey: "unknown-page", Works: []stationbrowser.DouyinCreatorWork{
			{ID: "7391234567890123456", Title: "合成作品", Visibility: "公开"},
		}}, nil
	}
	code, read := f.request("POST", "/api/local/apps/observation", map[string]any{
		"app_id": "douyin", "connection_id": douyinapp.WebReadConnectionID,
		"content_id": douyinapp.WebWorksContentID, "field": "account_works", "refresh": true,
	}, true)
	if code != 200 || read["complete"] != false {
		t.Fatalf("unknown has_more claimed complete: %d %v", code, read)
	}
	code, catalog := f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false)
	if code != 200 || catalog["coverage"].(map[string]any)["state"] != "unknown" ||
		catalog["coverage"].(map[string]any)["has_more"] != nil {
		t.Fatalf("unknown catalog coverage: %d %v", code, catalog)
	}
}

func TestLocalDouyinCatalogHasMoreWhenLocalLimitSplitsFinalPlatformPage(t *testing.T) {
	f, manager := newLocalDouyinWebFixture(t)
	initializeDouyinWeb(t, f)
	_, view := f.request("POST", localDouyinWebRoute, map[string]any{"action": "begin", "revision": 0, "approve_profile": true}, true)
	_, view = f.request("POST", localDouyinWebRoute, map[string]any{"action": "confirm", "revision": view["revision"], "attempt_id": view["attempt_id"]}, true)
	manager.readWorks = func(_ context.Context, _ string, _ stationbrowser.DouyinCreatorWorksRequest, authorize func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
		if err := authorize(); err != nil {
			return stationbrowser.DouyinCreatorWorksPage{}, err
		}
		return stationbrowser.DouyinCreatorWorksPage{Account: "local-limit-account", PageKey: "final-platform-page", CoverageKnown: true,
			Works: []stationbrowser.DouyinCreatorWork{
				{ID: "7391234567890123456", Title: "第一件", Visibility: "公开"},
				{ID: "7391234567890123457", Title: "第二件", Visibility: "公开"},
			}}, nil
	}
	request := map[string]any{"app_id": "douyin", "connection_id": douyinapp.WebReadConnectionID,
		"content_id": douyinapp.WebWorksContentID, "field": "account_works", "limit": 1, "refresh": true}
	if code, out := f.request("POST", "/api/local/apps/observation", request, true); code != 200 || out["complete"] != false {
		t.Fatalf("split final platform page: %d %v", code, out)
	}
	code, catalog := f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false)
	coverage := catalog["coverage"].(map[string]any)
	if code != 200 || coverage["state"] != "partial" || coverage["has_more"] != true || coverage["loaded"] != float64(1) {
		t.Fatalf("local remainder was hidden: %d %v", code, catalog)
	}
	request["refresh"] = false
	if code, out := f.request("POST", "/api/local/apps/observation", request, true); code != 200 || out["complete"] != true {
		t.Fatalf("finish local remainder: %d %v", code, out)
	}
	code, catalog = f.request(http.MethodGet, "/api/local/apps/douyin/works", nil, false)
	coverage = catalog["coverage"].(map[string]any)
	if code != 200 || coverage["state"] != "complete" || coverage["has_more"] != false || coverage["loaded"] != float64(2) {
		t.Fatalf("final platform page not complete: %d %v", code, catalog)
	}
}

func TestLocalDouyinCreatorCommentReplyEvidenceSurvivesResolverRestart(t *testing.T) {
	f, m, _, view := syntheticInteractionFixture(t, true)
	code, view := f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_works", "revision": view["revision"], "allow_works": true}, true)
	if code != 200 {
		t.Fatalf("enable own works: %d %v", code, view)
	}
	m.readWorks = func(_ context.Context, _ string, _ stationbrowser.DouyinCreatorWorksRequest, authorize func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
		if err := authorize(); err != nil {
			return stationbrowser.DouyinCreatorWorksPage{}, err
		}
		return stationbrowser.DouyinCreatorWorksPage{Account: "synthetic-owner", PageKey: "synthetic-page", CoverageKnown: true, Works: []stationbrowser.DouyinCreatorWork{
			{ID: "7391234567890123456", Title: "合成公开作品", Visibility: "公开", Video: true},
			{ID: "7391234567890123457", Title: "合成私密作品", Visibility: "仅自己可见", Video: true},
		}}, nil
	}
	m.readComments = func(_ context.Context, _ string, input stationbrowser.DouyinCommentsRequest, authorize func() error) (stationbrowser.DouyinCommentPage, error) {
		if input.VideoID != "7391234567890123456" {
			t.Errorf("wrong video admitted: %s", input.VideoID)
		}
		if err := authorize(); err != nil {
			return stationbrowser.DouyinCommentPage{}, err
		}
		return stationbrowser.DouyinCommentPage{Complete: true, Comments: []stationbrowser.DouyinComment{{ID: "123", Author: "合成", AuthorID: "synthetic", Text: "合成原评论"}}}, nil
	}
	const path = "/api/local/apps/observation"
	read := map[string]any{"app_id": "douyin", "connection_id": douyinapp.WebReadConnectionID, "content_id": douyinapp.WebWorksContentID, "field": "account_works"}
	code, result := f.request("POST", path, read, true)
	if code != 200 || len(result["chunks"].([]any)) != 2 {
		t.Fatalf("works list: %d %v", code, result)
	}
	chunks := result["chunks"].([]any)
	own := chunks[0].(map[string]any)["follow_up_content_id"].(string)
	private := chunks[1].(map[string]any)["follow_up_content_id"].(string)
	entry, _ := f.handler.chat.applications.Lookup("douyin")
	restarted := &localDouyinWebInteraction{home: f.handler.home, installation: entry.InstallationID}
	access, err := restarted.access(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	draft := apphost.InteractionDraft{Target: restarted.ref(access), ContentID: own, Kind: "reply_comment", CommentID: "123", Text: "合成回复"}
	if _, err := restarted.ResolveInteractionSubject(t.Context(), draft); err == nil {
		t.Fatal("unread creator comment admitted")
	}
	read["field"], read["content_id"] = "comments", private
	if code, _ := f.request("POST", path, read, true); code != 403 {
		t.Fatalf("private creator comments exposed: %d", code)
	}
	read["content_id"] = own
	if code, result := f.request("POST", path, read, true); code != 200 {
		t.Fatalf("creator comments: %d %v", code, result)
	}
	draft.CommentVersion, err = restarted.ResolveInteractionSubject(t.Context(), draft)
	if err != nil || draft.CommentVersion == "" {
		t.Fatalf("persisted comment evidence: %v", err)
	}
	grant, err := restarted.GrantInteraction(t.Context(), draft)
	if err != nil || !grant.Allowed {
		t.Fatalf("grant after resolver restart: %+v %v", grant, err)
	}
	if code, _ := f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_works", "revision": view["revision"], "allow_works": false}, true); code != 200 {
		t.Fatalf("revoke works: %d", code)
	}
	if grant, _ := restarted.GrantInteraction(t.Context(), draft); grant.Allowed {
		t.Fatal("revoked creator evidence still authorized a reply")
	}
}

func TestLocalDouyinCreatorAccountSwitchInvalidatesDurableTargets(t *testing.T) {
	f, manager, _, view := syntheticInteractionFixture(t, true)
	if code, out := f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_works", "revision": view["revision"], "allow_works": true}, true); code != 200 {
		t.Fatal(code, out)
	}
	const video = "7391234567890123456"
	account, visibility := "synthetic-original-owner", "公开"
	worksReads := 0
	readWorks := func(_ context.Context, _ string, _ stationbrowser.DouyinCreatorWorksRequest, authorize func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
		worksReads++
		return stationbrowser.DouyinCreatorWorksPage{Account: account, PageKey: "same-video-id", CoverageKnown: true,
			Works: []stationbrowser.DouyinCreatorWork{{ID: video, Title: "合成作品", Visibility: visibility, Video: true}}}, authorize()
	}
	manager.readWorks = readWorks
	manager.readComments = func(_ context.Context, _ string, request stationbrowser.DouyinCommentsRequest, authorize func() error) (stationbrowser.DouyinCommentPage, error) {
		if request.VideoID != video {
			t.Error("wrong source video")
		}
		return stationbrowser.DouyinCommentPage{Complete: true, Comments: []stationbrowser.DouyinComment{
			{ID: "123", Author: "合成", AuthorID: "synthetic", Text: "合成评论"},
		}}, authorize()
	}
	const path = "/api/local/apps/observation"
	list := map[string]any{"app_id": "douyin", "connection_id": douyinapp.WebReadConnectionID, "content_id": douyinapp.WebWorksContentID, "field": "account_works", "refresh": true}
	code, page := f.request("POST", path, list, true)
	if code != 200 {
		t.Fatal(code, page)
	}
	content := page["chunks"].([]any)[0].(map[string]any)["follow_up_content_id"].(string)
	comments := map[string]any{"app_id": "douyin", "connection_id": douyinapp.WebReadConnectionID, "content_id": content, "field": "comments"}
	if code, out := f.request("POST", path, comments, true); code != 200 {
		t.Fatal(code, out)
	}
	f.server.Close()
	if err := f.handler.Close(); err != nil {
		t.Fatal(err)
	}
	registry, err := apphost.New(douyinapp.New(filepath.Join(f.dir, "apps", "douyin")).Registration())
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewLocalHomeHandlerWithApps(f.dir, f.root, "synthetic-local-password", "", registry)
	if err != nil {
		t.Fatal(err)
	}
	f = newLocalAppObservationFixtureWithHandler(t, handler, f.dir, f.root)
	f.login()
	f.handler.home.douyinWeb.available = func() bool { return true }
	f.handler.home.douyinWeb.readWorks = readWorks
	commentReads := 0
	f.handler.home.douyinWeb.readComments = func(context.Context, string, stationbrowser.DouyinCommentsRequest, func() error) (stationbrowser.DouyinCommentPage, error) {
		commentReads++
		return stationbrowser.DouyinCommentPage{}, nil
	}
	entry, _ := f.handler.chat.applications.Lookup("douyin")
	provider := &localDouyinWebInteraction{home: f.handler.home, installation: entry.InstallationID}
	access, err := provider.access(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	draft := apphost.InteractionDraft{Target: provider.ref(access), ContentID: content, Kind: "reply_comment", CommentID: "123"}
	if _, err := provider.ResolveInteractionSubject(t.Context(), draft); err != nil {
		t.Fatal("unchanged creator proof did not survive restart", err)
	}
	visibility = "仅自己可见"
	if code, out := f.request("POST", path, comments, true); code != 409 || commentReads != 0 {
		t.Fatal("private work reached the public comments reader", code, out, commentReads)
	}
	account, visibility = "synthetic-other-owner", "公开"
	if code, out := f.request("POST", path, comments, true); code != 409 || out["chunks"] != nil || commentReads != 0 {
		t.Fatal("switched account reached the comments reader after restart", code, out, commentReads)
	}
	if _, err := provider.ResolveInteractionSubject(t.Context(), draft); err == nil {
		t.Fatal("old comment remained an authorized reply target")
	}
	account = "synthetic-original-owner"
	priorReads := worksReads
	if code, out := f.request("POST", path, list, true); code != 409 || out["chunks"] != nil || worksReads != priorReads {
		t.Fatal("account change was silently reset", code, out)
	}
}
