package douyindesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	sb "wechat-bot/internal/stationbrowser"
)

func TestDesktopNoticeScopeAndCheckpoint(t *testing.T) {
	l, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.web = fixtureBrowser()
	ctx := t.Context()
	if err := l.setSession(session{Account: "合成甲", Profile: "syntheticProfile12345"}); err != nil {
		t.Fatal(err)
	}
	do := func(q request, expected error) any {
		t.Helper()
		out, e := lockedAction(ctx, l, q)
		if !errors.Is(e, expected) {
			t.Fatalf("%s: got %v, expected %v", q.Action, e, expected)
		}
		return out
	}
	enable := request{Action: "notice-enable", Revision: l.session.Revision}
	do(enable, sb.ErrDouyinNoticeMarksRead)
	enable.MarkRead = true
	l.web.identity = func(context.Context, string, func() error) (string, string, error) { return "wrong", "合成乙", nil }
	do(enable, sb.ErrDouyinNoticeAccountChanged)
	l.web = fixtureBrowser()
	grant := do(enable, nil).(status)
	if !grant.Notices || grant.Comments {
		t.Fatal(grant)
	}
	read := request{Action: "notice-sync", Revision: grant.Revision}
	do(read, sb.ErrDouyinNoticeMarksRead)
	read.MarkRead = true
	read.Cursor = "made-up"
	do(read, sb.ErrDouyinNoticeCursorChanged)
	read.Cursor = ""
	read.Limit = sb.MaxDouyinNoticePages + 1
	if _, err := lockedAction(ctx, l, read); err == nil {
		t.Fatal("silent page cap")
	}
	read.Limit = 1
	first := do(read, nil).(noticeList)
	if first.Cursor == "" || len(first.Items) != 2 {
		t.Fatal(first)
	}
	raw, _ := json.Marshal(first)
	for _, needle := range []string{"synthetic-private", "notice-", "合成", "Digest"} {
		if bytes.Contains(raw, []byte(needle)) {
			t.Fatal("private data in response")
		}
	}
	data, e := os.ReadFile(filepath.Join(l.dir, "notices-"+cacheName(l.session.Account+"/"+l.session.NoticeAccount)))
	if e != nil || bytes.Contains(data, []byte("880002")) {
		t.Fatal("expected encrypted cache", e)
	}
	read.Cursor = first.Cursor
	for _, bad := range []sb.DouyinNoticePage{{Account: l.session.NoticeAccount, CreatorAccount: "other"}, {Account: "other", CreatorAccount: l.session.Account}} {
		l.web.notices = func(context.Context, string, sb.DouyinNoticeRequest, func() error) (sb.DouyinNoticePage, error) {
			return bad, nil
		}
		do(read, sb.ErrDouyinNoticeAccountChanged)
	}
	list := request{Action: "notice-list", Revision: grant.Revision}
	if do(list, nil).(noticeList).Cursor != first.Cursor {
		t.Fatal("mismatch changed checkpoint")
	}
	l.web = fixtureBrowser()
	next := do(read, nil).(noticeList)
	if len(next.Items) != 3 || next.Pages != 2 || next.Cursor != "" {
		t.Fatal(next)
	}
	do(read, sb.ErrDouyinNoticeCursorChanged)
	revoke := do(request{Action: "notice-disable", Revision: grant.Revision}, nil).(status)
	do(list, errSession)
	list.Revision = revoke.Revision
	do(list, errSession)
	read.Revision = revoke.Revision
	do(read, errSession)
}
