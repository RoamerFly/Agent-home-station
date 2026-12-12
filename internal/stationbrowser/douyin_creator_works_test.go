package stationbrowser

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCreatorWorksKeepsMissingStatusFieldsAsUnknown(t *testing.T) {
	const id = "7391234567890123456"
	for _, missing := range []string{"is_private", "in_reviewing", "is_delete", "is_prohibited"} {
		status := map[string]any{"aweme_id": id, "is_private": false, "private_status": 0,
			"in_reviewing": false, "is_delete": false, "is_prohibited": false}
		delete(status, missing)
		raw, err := json.Marshal(map[string]any{"status_code": 0, "has_more": false, "aweme_list": []any{
			map[string]any{"aweme_id": id, "author": map[string]any{"uid": "123456789012345678"}, "status": status},
		}})
		if err != nil {
			t.Fatal(err)
		}
		page, err := creatorWorksPage(raw)
		if err != nil || len(page.Works) != 1 || page.Works[0].ID != id ||
			page.Works[0].Visibility != "待核对" && missing != "in_reviewing" ||
			page.Works[0].ReviewStatus != "unknown" || !page.Works[0].Reviewing {
			t.Fatalf("missing %s did not retain an ineligible unknown work: %+v %v", missing, page, err)
		}
	}
}

func TestCreatorWorksReportsRejectedCreatorAccess(t *testing.T) {
	// The private workbench profile can have a Douyin session cookie while
	// the creator service still refuses its work list.
	raw := []byte(`{"status_code":8,"has_more":null,"total":null,"items":[],"aweme_list":[]}`)
	if _, err := creatorWorksPage(raw); !errors.Is(err, ErrCreatorWorksAccessRejected) {
		t.Fatalf("creator access rejection lost: %v", err)
	}
}

func TestCreatorWorksJoinsItemAndAwemeListWithoutLosingOwnerProof(t *testing.T) {
	const id = "7391234567890123456"
	build := func(owner any) []byte {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"status_code": 0, "has_more": false, "max_cursor": "1795702565",
			"items":      []any{map[string]any{"id": id, "description": "合成作品正文", "create_time": 1795702565, "author_user_id": owner}},
			"aweme_list": []any{map[string]any{"item_id": id, "duration": 45000}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	page, err := creatorWorksPage(build("123456789012345678"))
	if err != nil || len(page.Works) != 1 || page.Works[0].ID != id || page.Works[0].Title != "合成作品正文" ||
		page.Works[0].Caption != "合成作品正文" || !page.Works[0].Video || !page.Works[0].Reviewing ||
		page.Works[0].ReviewStatus != "unknown" || page.Account == "" || page.MaxCursor != "1795702565" ||
		len(page.PageIDs) != 1 || page.PageIDs[0] != id {
		t.Fatalf("joined creator page: %+v %v", page, err)
	}
	if _, err := creatorWorksPage(build(nil)); !errors.Is(err, ErrCreatorWorksOwnerUnverified) {
		t.Fatalf("unproven owner was accepted: %v", err)
	}
}

func TestCreatorWorksAcceptsRichBoundedFirstPage(t *testing.T) {
	const id = "7391234567890123456"
	item := map[string]any{
		"aweme_id": id,
		"author":   map[string]any{"uid": "123456789012345678"},
		"status": map[string]any{"aweme_id": id, "is_private": false, "private_status": 0,
			"in_reviewing": false, "is_delete": false, "is_prohibited": false},
		"media_variants": strings.Repeat("x", 300<<10),
	}
	raw, err := json.Marshal(map[string]any{"status_code": 0, "has_more": false, "aweme_list": []any{item}})
	if err != nil || len(raw) <= 256<<10 {
		t.Fatalf("synthetic page did not exceed former 256 KiB limit: %d %v", len(raw), err)
	}
	page, err := creatorWorksPage(raw)
	if err != nil || len(page.Works) != 1 || page.Works[0].ID != id || page.Account == "" || !page.CoverageKnown {
		t.Fatalf("rich first page lost verified work: %+v %v", page, err)
	}
	item["media_variants"] = strings.Repeat("x", creatorWorksResponseMax)
	raw, err = json.Marshal(map[string]any{"status_code": 0, "has_more": false, "aweme_list": []any{item}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := creatorWorksPage(raw); !errors.Is(err, ErrCreatorWorksResponseTooLarge) {
		t.Fatalf("oversized page was not bounded explicitly: %v", err)
	}
}

func TestCreatorWorksOnlyExcludesExplicitDeletedOrProhibited(t *testing.T) {
	const id = "7391234567890123456"
	for _, excluded := range []string{"is_delete", "is_prohibited"} {
		status := map[string]any{"aweme_id": id, "is_private": false, "private_status": 0,
			"in_reviewing": false, "is_delete": false, "is_prohibited": false}
		status[excluded] = true
		raw, err := json.Marshal(map[string]any{"status_code": 0, "has_more": false, "aweme_list": []any{
			map[string]any{"aweme_id": id, "author": map[string]any{"uid": "123456789012345678"}, "status": status},
		}})
		if err != nil {
			t.Fatal(err)
		}
		page, err := creatorWorksPage(raw)
		if err != nil || len(page.Works) != 0 || page.Account == "" {
			t.Fatalf("explicit %s should retain the verified owner while excluding the work: %+v %v", excluded, page, err)
		}
	}
}

func TestCreatorWorksExtractsOwnerBoundCoverCandidates(t *testing.T) {
	const id = "7391234567890123456"
	const thumbnail = "https://p3.douyinpic.com/synthetic/cover.jpeg?signature=short-lived"
	raw, err := json.Marshal(map[string]any{"status_code": 0, "has_more": false, "items": []any{
		map[string]any{"id": id, "author_user_id": "123456789012345678", "duration": 1000,
			"status": map[string]any{"aweme_id": id, "is_private": true, "private_status": 1,
				"in_reviewing": false, "is_delete": false, "is_prohibited": false},
			"video": map[string]any{"cover": map[string]any{"url_list": []string{"https://evil.example/cover.png", thumbnail, thumbnail}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	page, err := creatorWorksPage(raw)
	if err != nil || len(page.Works) != 1 || page.Works[0].Visibility != "仅自己可见" ||
		len(page.Works[0].CoverURLs) != 1 || page.Works[0].CoverURLs[0] != thumbnail || len(page.Works[0].Images) != 0 {
		t.Fatalf("private cover was not isolated from public image evidence: %+v %v", page, err)
	}
}

func TestCreatorWorksReadsLivePhotoAsImagePost(t *testing.T) {
	raw := []byte(`{"status_code":0,"has_more":false,"aweme_list":[{
		"aweme_id":"7391234567890123456","author":{"uid":"123456789012345678"},"duration":4000,
		"status":{"is_private":false,"private_status":0,"in_reviewing":false,"is_delete":false,"is_prohibited":false},
		"images":[{"url_list":["https://p3.douyinpic.com/synthetic/still.gif"]},
			{"url_list":["https://p3.douyinpic.com/synthetic/cover.jpg"],
			"video":{"play_addr":{"url_list":["https://invalid.example/live.mp4","https://v3.douyinvod.com/synthetic/live.mp4"]}}}]
	}]}`)
	page, err := creatorWorksPage(raw)
	if err != nil || len(page.Works) != 1 {
		t.Fatalf("creator page: %+v %v", page, err)
	}
	work := page.Works[0]
	if work.Video || len(work.Images) != 2 || len(work.LivePhotos) != 2 || work.LivePhotos[0] != "" ||
		work.LivePhotos[1] != "https://v3.douyinvod.com/synthetic/live.mp4" {
		t.Fatalf("gallery media: %+v", work)
	}
}
