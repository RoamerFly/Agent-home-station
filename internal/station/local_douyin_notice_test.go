package station

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/stationbrowser"
)

func TestLocalDouyinNoticeUnknownContinuationCannotReplay(t *testing.T) {
	f, manager, view := syntheticNoticeFixture(t, true)
	reads := 0
	manager.readNotice = func(_ context.Context, _ string, in stationbrowser.DouyinNoticeRequest, authorize func() error) (stationbrowser.DouyinNoticePage, error) {
		reads++
		if err := authorize(); err != nil {
			return stationbrowser.DouyinNoticePage{}, err
		}
		if in.After.Pages != 0 {
			return stationbrowser.DouyinNoticePage{}, errors.New("synthetic unknown response")
		}
		return stationbrowser.DouyinNoticePage{Account: in.Account, HasMore: true, PagesRead: 1,
			Next: stationbrowser.DouyinNoticeCheckpoint{Pages: 1, Digest: [32]byte{1}}}, nil
	}
	post := func(action string, continuation, ticket any) (int, map[string]any) {
		return f.request("POST", localDouyinNoticePath, map[string]any{"action": action, "revision": view["revision"],
			"allow_mark_read": true, "continuation": continuation, "ticket": ticket}, true)
	}
	code, prepared := post("prepare", "", "")
	if code != 200 {
		t.Fatal(code, prepared)
	}
	code, first := post("read", "", prepared["ticket"])
	if code != 200 || first["continuation"] == "" {
		t.Fatal(code, first)
	}
	code, prepared = post("prepare", first["continuation"], "")
	if code != 200 {
		t.Fatal(code, prepared)
	}
	if code, out := post("read", first["continuation"], prepared["ticket"]); code != 503 {
		t.Fatal(code, out)
	}
	if code, out := post("prepare", first["continuation"], ""); code != 409 || reads != 2 {
		t.Fatal("uncertain continuation issued another ticket", code, out, reads)
	}
}

func TestLocalDouyinNoticeRequiresSeparateOwnerConsentAndSingleUseRead(t *testing.T) {
	f, manager := newLocalDouyinWebFixture(t)
	initializeDouyinWeb(t, f)
	_, login := f.request("POST", localDouyinWebRoute, map[string]any{"action": "begin", "revision": 0, "approve_profile": true}, true)
	_, login = f.request("POST", localDouyinWebRoute, map[string]any{"action": "confirm", "revision": login["revision"], "attempt_id": login["attempt_id"]}, true)
	account := strings.Repeat("a", 64)
	checkpoint := stationbrowser.DouyinNoticeCheckpoint{Pages: 1, Digest: [32]byte{1}}
	probes, reads := 0, 0
	revokeDuringRead := false
	manager.probeNotice = func(_ context.Context, _ string, check func() error) (string, error) {
		probes++
		return account, check()
	}
	manager.readNotice = func(_ context.Context, _ string, request stationbrowser.DouyinNoticeRequest, check func() error) (stationbrowser.DouyinNoticePage, error) {
		if request.Account != account || !request.AllowMarkRead {
			t.Error("read lost its account or explicit marking authorization")
		}
		reads++
		if request.Pages < 1 || request.Pages > 5 {
			t.Error("lost effective page count")
		}
		if request.After.Pages != 0 && request.After != checkpoint {
			t.Error("lost trusted checkpoint")
		}
		if err := check(); err != nil {
			return stationbrowser.DouyinNoticePage{}, err
		}
		if revokeDuringRead {
			code, _ := f.request("POST", localDouyinNoticePath, map[string]any{"action": "revoke", "revision": login["revision"]}, true)
			if code != http.StatusOK {
				t.Errorf("in-flight revocation status = %d", code)
			}
		}
		return stationbrowser.DouyinNoticePage{Account: account, HasMore: request.After.Pages == 0, PagesRead: 1, Next: checkpoint, RenderedText: "合成通知正文", Items: []stationbrowser.DouyinNotice{
			{ID: "1234", Type: 2, CreatedAt: 1700000000, WorkID: "5678"},
		}}, nil
	}
	post := func(action string, extra map[string]any, csrf bool) (int, map[string]any) {
		payload := map[string]any{"action": action, "revision": login["revision"]}
		for key, value := range extra {
			payload[key] = value
		}
		return f.request("POST", localDouyinNoticePath, payload, csrf)
	}
	_, view := f.request("GET", localDouyinWebRoute, nil, false)
	if view["notice_bound"] != false || probes != 0 || reads != 0 {
		t.Fatalf("opening status touched the platform: %v", view)
	}
	if status, _ := post("bind", nil, false); status != http.StatusForbidden || probes != 0 {
		t.Fatalf("binding bypassed CSRF: %d", status)
	}
	if status, _ := post("prepare", map[string]any{"allow_mark_read": true}, true); status != http.StatusForbidden {
		t.Fatalf("unbound prepare: %d", status)
	}
	status, bound := post("bind", nil, true)
	if status != http.StatusOK || bound["notice_bound"] != true || bound["notice_account"] != nil || probes != 1 || reads != 0 {
		t.Fatalf("bind = %d %v, probes=%d reads=%d", status, bound, probes, reads)
	}
	login["revision"] = bound["revision"]
	if status, _ := post("prepare", nil, true); status != http.StatusForbidden {
		t.Fatalf("prepare without marking consent: %d", status)
	}
	prepare := func(extra ...map[string]any) map[string]any {
		t.Helper()
		parameters := map[string]any{"allow_mark_read": true}
		if len(extra) > 0 {
			for key, value := range extra[0] {
				parameters[key] = value
			}
		}
		status, prepared := post("prepare", parameters, true)
		if status != http.StatusOK || prepared["ticket"] == nil {
			t.Fatalf("prepare = %d %v", status, prepared)
		}
		parameters["ticket"] = prepared["ticket"]
		return parameters
	}
	payload := prepare()
	if status, _ := post("read", map[string]any{"ticket": payload["ticket"], "allow_mark_read": true, "pages": 2}, true); status != http.StatusConflict || reads != 0 {
		t.Fatalf("changed batch count reached browser: %d", status)
	}
	status, page := post("read", payload, true)
	rows, ok := page["items"].([]any)
	if status != http.StatusOK || !ok || len(rows) != 1 || page["has_more"] != true || page["rendered_text"] != "合成通知正文" || page["account"] != nil || page["pages_read"] != float64(1) || page["effective_pages"] != float64(1) || page["continuation"] == "" || reads != 1 {
		t.Fatalf("read = %d %v, reads=%d", status, page, reads)
	}
	if status, _ := post("read", payload, true); status != http.StatusConflict || reads != 1 {
		t.Fatalf("duplicate ticket reached browser: %d, reads=%d", status, reads)
	}
	cursor := page["continuation"]
	other := *f
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	other.client = &http.Client{Jar: jar}
	other.login()
	if status, _ := other.request("POST", localDouyinNoticePath, map[string]any{"action": "prepare", "revision": login["revision"], "allow_mark_read": true, "continuation": cursor}, true); status != http.StatusConflict || reads != 1 {
		t.Fatalf("continuation crossed owner browser sessions: %d", status)
	}
	if status, _ := post("prepare", map[string]any{"allow_mark_read": true, "continuation": "forged"}, true); status != http.StatusConflict {
		t.Fatalf("forged cursor: %d", status)
	}
	payload = prepare(map[string]any{"pages": 2, "continuation": cursor})
	if status, _ := post("read", map[string]any{"ticket": payload["ticket"], "allow_mark_read": true, "pages": 2}, true); status != http.StatusConflict || reads != 1 {
		t.Fatalf("changed continuation reached browser: %d", status)
	}
	status, next := post("read", payload, true)
	if status != http.StatusOK || next["has_more"] != false || next["continuation"] != "" || next["effective_pages"] != float64(2) || reads != 2 {
		t.Fatalf("continuation read: %d %v", status, next)
	}
	if status, _ := post("prepare", map[string]any{"allow_mark_read": true, "continuation": cursor}, true); status != http.StatusConflict {
		t.Fatalf("consumed continuation reused: %d", status)
	}
	manager.mu.Lock()
	manager.noticeCursors["expired"] = localDouyinNoticeContinuation{expires: time.Now().Add(-time.Second)}
	manager.mu.Unlock()
	if status, _ := post("prepare", map[string]any{"allow_mark_read": true, "continuation": "expired"}, true); status != http.StatusConflict {
		t.Fatalf("expired continuation reused: %d", status)
	}
	for _, count := range []int{-1, 6} {
		if status, _ := post("prepare", map[string]any{"allow_mark_read": true, "pages": count}, true); status != http.StatusBadRequest {
			t.Fatalf("explicit batch silently clamped: %d", status)
		}
	}
	revokeDuringRead = true
	payload = prepare()
	if status, page := post("read", payload, true); status != http.StatusConflict || page["items"] != nil || page["rendered_text"] != nil || reads != 3 {
		t.Fatalf("late result passed revocation: %d %v, reads=%d", status, page, reads)
	}
	_, view = f.request("GET", localDouyinWebRoute, nil, false)
	if view["notice_bound"] != false {
		t.Fatalf("revocation not persisted: %v", view)
	}
}

func TestLocalDouyinNoticeEnableUsesSavedLoginInOneRequest(t *testing.T) {
	f, manager := newLocalDouyinWebFixture(t)
	initializeDouyinWeb(t, f)
	_, login := f.request("POST", localDouyinWebRoute, map[string]any{"action": "begin", "revision": 0, "approve_profile": true}, true)
	_, login = f.request("POST", localDouyinWebRoute, map[string]any{"action": "confirm", "revision": login["revision"], "attempt_id": login["attempt_id"]}, true)
	revision := login["revision"]
	failProbe := true
	probes, reads := 0, 0
	manager.probeNotice = func(_ context.Context, _ string, authorize func() error) (string, error) {
		probes++
		if failProbe {
			return "", stationbrowser.ErrDouyinWebLoginRequired
		}
		return strings.Repeat("a", 64), authorize()
	}
	manager.readNotice = func(context.Context, string, stationbrowser.DouyinNoticeRequest, func() error) (stationbrowser.DouyinNoticePage, error) {
		reads++
		return stationbrowser.DouyinNoticePage{}, errors.New("enable must not read notices")
	}
	enable := func(csrf, markRead bool) (int, map[string]any) {
		return f.request("POST", localDouyinNoticePath, map[string]any{
			"action": "enable", "revision": revision, "allow_mark_read": markRead,
		}, csrf)
	}
	if code, _ := enable(false, true); code != 403 || probes != 0 {
		t.Fatalf("missing CSRF reached the probe: %d", code)
	}
	if code, _ := enable(true, false); code != 403 || probes != 0 {
		t.Fatalf("missing consent reached the probe: %d", code)
	}
	if code, _ := enable(true, true); code != 409 || probes != 1 {
		t.Fatalf("login failure returned %d", code)
	}
	_, view := f.request("GET", localDouyinWebRoute, nil, false)
	if view["notice_bound"] != false || view["notice_agent_enabled"] != false || view["revision"] != revision {
		t.Fatalf("failed probe changed the saved grant: %v", view)
	}
	failProbe = false
	code, effective := enable(true, true)
	if code != 200 || effective["notice_bound"] != true || effective["notice_agent_enabled"] != true ||
		effective["revision"] != revision.(float64)+1 || probes != 2 || reads != 0 ||
		effective["notice_account"] != nil || effective["replies_enabled"] != false || effective["auto_comment_likes_enabled"] != false {
		t.Fatalf("enable = %d, view=%v, probes=%d reads=%d", code, effective, probes, reads)
	}
	code, disabled := f.request("POST", localDouyinWebRoute, map[string]any{
		"action": "set_notice_agent", "revision": effective["revision"], "allow_notice_agent": false,
	}, true)
	if code != 200 || disabled["notice_agent_enabled"] != false {
		t.Fatalf("disable = %d %v", code, disabled)
	}
	revision = disabled["revision"]
	code, effective = enable(true, true)
	if code != 200 || effective["notice_agent_enabled"] != true || probes != 2 || reads != 0 {
		t.Fatalf("enable reused binding incorrectly: %d %v probes=%d reads=%d", code, effective, probes, reads)
	}
}

func TestLocalDouyinCommentWorkbenchAuthorization(t *testing.T) {
	f, manager := newLocalDouyinWebFixture(t)
	initializeDouyinWeb(t, f)
	_, login := f.request("POST", localDouyinWebRoute, map[string]any{"action": "begin", "revision": 0, "approve_profile": true}, true)
	_, login = f.request("POST", localDouyinWebRoute, map[string]any{"action": "confirm", "revision": login["revision"], "attempt_id": login["attempt_id"]}, true)
	_, login = f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_works", "revision": login["revision"], "allow_works": false}, true)
	_, login = f.request("POST", localDouyinWebRoute, map[string]any{"action": "set_read", "revision": login["revision"], "allow_read": false}, true)
	revision := login["revision"].(float64)
	probes := 0
	var probeErr error = stationbrowser.ErrDouyinWebLoginRequired
	account := strings.Repeat("a", 64)
	manager.probeNotice = func(_ context.Context, _ string, authorize func() error) (string, error) {
		probes++
		if probeErr != nil {
			return "", probeErr
		}
		return account, authorize()
	}
	manager.readNotice = func(context.Context, string, stationbrowser.DouyinNoticeRequest, func() error) (stationbrowser.DouyinNoticePage, error) {
		t.Error("granting access must not read notifications")
		return stationbrowser.DouyinNoticePage{}, errors.New("unexpected read")
	}
	enable := func(markRead, replies bool) (int, map[string]any) {
		return f.request("POST", localDouyinNoticePath, map[string]any{
			"action": "enable_comment_workbench", "revision": revision, "allow_mark_read": markRead, "allow_replies": replies,
		}, true)
	}
	if code, _ := enable(false, false); code != 403 || probes != 0 {
		t.Fatalf("request without notification consent reached browser: status=%d", code)
	}
	if code, _ := enable(true, true); code != 409 || probes != 1 {
		t.Fatalf("failed verification should block all new grants: status=%d", code)
	}
	_, afterFailure := f.request("GET", localDouyinWebRoute, nil, false)
	for _, field := range []string{"works_enabled", "read_enabled", "comments_enabled", "notice_agent_enabled", "replies_enabled"} {
		if afterFailure[field] != false || afterFailure["revision"] != revision {
			t.Fatalf("failed verification changed %s: %v", field, afterFailure)
		}
	}
	probeErr = nil
	code, granted := enable(true, false)
	if code != 200 || granted["revision"] != revision+1 || granted["read_scope"] != "home_and_videos" || probes != 2 {
		t.Fatalf("combined authorization: status=%d view=%v probes=%d", code, granted, probes)
	}
	for _, field := range []string{"works_enabled", "read_enabled", "comments_enabled", "notice_bound", "notice_agent_enabled"} {
		if granted[field] != true {
			t.Errorf("missing %s: %v", field, granted)
		}
	}
	for _, field := range []string{"replies_enabled", "likes_enabled", "auto_comment_likes_enabled", "publish_enabled"} {
		if granted[field] != false {
			t.Errorf("unexpected %s: %v", field, granted)
		}
	}
	revision++
	code, granted = enable(true, true)
	if code != 200 || granted["replies_enabled"] != true || granted["revision"] != revision+1 {
		t.Fatalf("explicit reply grant: status=%d view=%v", code, granted)
	}
	revision++
	code, granted = enable(true, false)
	if code != 200 || granted["replies_enabled"] != true || granted["revision"] != revision {
		t.Fatalf("repeat authorization changed existing grants: status=%d view=%v", code, granted)
	}
	account = strings.Repeat("b", 64)
	if code, _ := enable(true, true); code != 409 {
		t.Fatalf("different account used the old confirmation: status=%d", code)
	}
}
