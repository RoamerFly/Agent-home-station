package station

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"wechat-bot/internal/stationbrowser"
)

func TestLocalDouyinPublicGalleryFiltersAndServesMedia(t *testing.T) {
	f, manager := newLocalDouyinWebFixture(t)
	initializeDouyinWeb(t, f)
	_, login := f.request("POST", localDouyinWebRoute, map[string]any{"action": "begin", "revision": 0, "approve_profile": true}, true)
	_, login = f.request("POST", localDouyinWebRoute, map[string]any{"action": "confirm", "revision": login["revision"], "attempt_id": login["attempt_id"]}, true)
	identity, err := f.handler.home.identity.Read()
	if err != nil || identity.LocalOwner == nil {
		t.Fatal(err)
	}
	record, _, err := manager.noticeState(identity.FishID)
	if err != nil {
		t.Fatal(err)
	}
	const galleryID, privateID, reviewingID, unknownID = "101", "102", "103", "104"
	const source = "https://p3.douyinpic.com/synthetic/original.gif?signature=fixture"
	const motion = "https://v3.douyinvod.com/synthetic/live.mp4?signature=fixture"
	work := stationbrowser.DouyinCreatorWork{ID: galleryID, Visibility: "公开", ReviewStatus: "not_reviewing", Images: []string{source, source}, LivePhotos: []string{"", ""}}
	page := stationbrowser.DouyinCreatorWorksPage{Account: localCheckpointKey("synthetic-gallery"), PageKey: "gallery", CoverageKnown: true, Works: []stationbrowser.DouyinCreatorWork{
		work, {ID: privateID, Visibility: "仅自己可见"}, {ID: reviewingID, Visibility: "公开", Reviewing: true}, {ID: unknownID, Visibility: "公开", ReviewStatus: "unknown"},
	}}
	observer := &localDouyinWebObservation{home: manager.home}
	access := observer.access(identity.FishID, identity.LocalOwner.ID, record, localDouyinWebView{})
	if err := observer.admitCreatorAccount(t.Context(), access, page.Account); err != nil {
		t.Fatal(err)
	}
	if err := manager.captureWorksCatalog(t.Context(), access, localCreatorWorksCursor{}, page, page.Works, len(page.Works)); err != nil {
		t.Fatal(err)
	}
	reads := 0
	manager.readWorks = func(_ context.Context, _ string, request stationbrowser.DouyinCreatorWorksRequest, check func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
		reads++
		if request.Page != 0 {
			t.Errorf("expected first creator page: %+v", request)
		}
		return page, check()
	}
	noteReads := 0
	manager.readNoteMotion = func(_ context.Context, _ string, id string, count int, check func() error) ([]string, error) {
		noteReads++
		if id != galleryID || count != 2 {
			t.Errorf("unexpected public note fallback: id=%s photos=%d", id, count)
		}
		return []string{"", motion}, check()
	}
	manager.readImages = func(_ context.Context, urls []string, check func() error) ([]stationbrowser.DouyinWebMedia, error) {
		if len(urls) != 1 || urls[0] != source {
			t.Errorf("unexpected image candidates: %v", urls)
		}
		return []stationbrowser.DouyinWebMedia{{Data: []byte("GIF89a synthetic"), ContentType: "image/gif"}}, check()
	}
	mp4 := []byte("\x00\x00\x00\x14ftypisom\x00\x00\x02\x00isom")
	manager.readLivePhoto = func(_ context.Context, url string, check func() error) (stationbrowser.DouyinWebMedia, error) {
		if url != motion {
			t.Errorf("unexpected motion source")
		}
		return stationbrowser.DouyinWebMedia{Data: mp4, ContentType: "video/mp4"}, check()
	}
	code, public := f.request(http.MethodGet, "/api/local/apps/douyin/works?view=public", nil, false)
	list := public["works"].([]any)
	if code != http.StatusOK || len(list) != 1 || list[0].(map[string]any)["id"] != galleryID {
		t.Fatalf("public list: %d %v", code, public)
	}
	if code, _ := f.request(http.MethodGet, "/api/local/apps/douyin/works/gallery/"+privateID, nil, false); code != http.StatusNotFound || reads != 0 || noteReads != 0 {
		t.Fatalf("private gallery reached the browser: %d", code)
	}
	const gallery = "/api/local/apps/douyin/works/gallery/" + galleryID
	code, manifest := f.request(http.MethodGet, gallery, nil, false)
	items := manifest["items"].([]any)
	if code != http.StatusOK || len(items) != 2 || items[0].(map[string]any)["motion"] != nil ||
		items[1].(map[string]any)["motion"] != gallery+"/1/motion" || strings.Contains(manifestJSON(t, manifest), "signature") {
		t.Fatalf("manifest: %d %v", code, manifest)
	}
	for _, test := range []struct{ path, mime, prefix string }{
		{"/0/image", "image/gif", "GIF89a"}, {"/1/motion", "video/mp4", string(mp4)},
	} {
		res, err := f.client.Get(f.server.URL + gallery + test.path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != test.mime || !bytes.HasPrefix(body, []byte(test.prefix)) {
			t.Fatalf("media %s: %d %v", test.path, res.StatusCode, err)
		}
	}
	if reads != 1 || noteReads != 1 {
		t.Fatalf("preview did not reuse media sources: creator=%d note=%d", reads, noteReads)
	}
	manager.readComments = func(_ context.Context, _ string, request stationbrowser.DouyinCommentsRequest, check func() error) (stationbrowser.DouyinCommentPage, error) {
		if !request.Note || request.VideoID != galleryID {
			t.Errorf("note comments used incorrect page: %+v", request)
		}
		return stationbrowser.DouyinCommentPage{Complete: true}, check()
	}
	const commentPath = "/api/local/apps/douyin/workbench/comments"
	if code, _ := f.request(http.MethodPost, commentPath, map[string]any{"action": "read", "work_id": galleryID}, true); code != http.StatusOK {
		t.Fatalf("public note comments could not be read: %d", code)
	}
	if code, _ := f.request(http.MethodPost, commentPath, map[string]any{"action": "like", "work_id": galleryID, "comment_id": "200"}, true); code != http.StatusConflict {
		t.Fatalf("video-only write was attempted on note: %d", code)
	}
	partial := stationbrowser.DouyinCreatorWorksPage{Account: page.Account, PageKey: "changed", CoverageKnown: true, HasMore: true, Works: []stationbrowser.DouyinCreatorWork{{ID: galleryID, Visibility: "仅自己可见"}}}
	if err := manager.captureWorksCatalog(t.Context(), access, localCreatorWorksCursor{}, partial, partial.Works, len(partial.Works)); err != nil {
		t.Fatal(err)
	}
	code, public = f.request(http.MethodGet, "/api/local/apps/douyin/works?view=public", nil, false)
	if code != http.StatusOK || len(public["works"].([]any)) != 0 {
		t.Fatalf("work newly marked private remained public: %d %v", code, public)
	}
	if code, _ := f.request(http.MethodGet, gallery+"/0/image", nil, false); code != http.StatusNotFound {
		t.Fatalf("stale preview still available after private status: %d", code)
	}
}

func manifestJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
