package douyincatalog

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	sb "wechat-bot/internal/stationbrowser"
)

func TestIndexReuseAtCapacity(t *testing.T) {
	var idx Index
	now := time.Now()
	req := sb.DouyinCreatorWorksRequest{}
	page := sb.DouyinCreatorWorksPage{Account: "owner", PageKey: "first"}
	rows := make([]sb.DouyinCreatorWork, maxEntries)
	for n := range rows {
		rows[n].ID = fmt.Sprint(n + 1)
	}
	rows[1].Visibility = "公开"
	rows[1].Images = []string{"https://fixture.douyinpic.com/gallery/1?sig=a"}
	rows[1].CoverURLs = []string{"temporary"}
	rows[1].LivePhotos = []string{"temporary"}
	add := func(grant string, batch []sb.DouyinCreatorWork) []string {
		t.Helper()
		ids, err := idx.Add("profile", grant, req, page, batch, now)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	ids := add("a", rows)
	rows[1].Images[0] = "https://fixture.douyinpic.com/gallery/1?sig=b"
	now = now.Add(time.Second)
	same := add("a", []sb.DouyinCreatorWork{rows[1], rows[1]})
	if same[0] != ids[1] || same[1] != ids[1] || len(idx.items) != maxEntries {
		t.Fatal("repeated read consumed another slot")
	}
	for _, id := range ids {
		if _, ok := idx.Get(id, "a"); !ok {
			t.Fatal("unexpected eviction")
		}
	}
	snap, ok := idx.Get(ids[1], "a")
	if !ok || snap.ImageKey == "" || snap.Work.Images != nil || snap.Work.LivePhotos != nil || snap.Work.CoverURLs != nil {
		t.Fatal("invalid image snapshot")
	}
	rows[1].Images[0] = "https://fixture.douyinpic.com/gallery/2?sig=c"
	page.Works = rows
	if _, err := CurrentImageURLs(snap, page); err == nil {
		t.Fatal("accepted a changed gallery")
	}
	changed := add("a", rows[1:2])[0]
	if changed == ids[1] {
		t.Fatal("reused changed work")
	}
	fresh := add("b", rows[1:2])[0]
	if _, ok := idx.Get(changed, "a"); ok || fresh == changed {
		t.Fatal("old grant")
	}
	now = now.Add(lifetime)
	if fresh == add("b", rows[1:2])[0] {
		t.Fatal("expired handle")
	}
	page.Account = "other"
	if _, err := idx.Add("profile", "b", req, page, rows, now); err == nil || len(idx.items) != 0 {
		t.Fatal("account changed")
	}
}

func TestCursorWithinAndAcrossPages(t *testing.T) {
	page := sb.DouyinCreatorWorksPage{Account: "owner", PageKey: "first", Works: []sb.DouyinCreatorWork{{ID: "1"}, {ID: "2"}}, HasMore: true, CoverageKnown: true}
	c, err := ParseCursor("", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1", "2"} {
		rows, res, err := c.Slice(page)
		if err != nil || len(rows) != 1 || rows[0].ID != id || res.Complete {
			t.Fatal("wrong page", err)
		}
		if _, err = ParseCursor(res.NextCursor, 2); err == nil {
			t.Fatal("limit changed")
		}
		c, err = ParseCursor(res.NextCursor, 1)
		if err != nil {
			t.Fatal(err)
		}
	}
	if c.Offset != 0 || c.Request != NextRequest(1, "owner", "first") {
		t.Fatal(c)
	}
}

func TestReadPageDeniedAccountReturnsNoSnapshot(t *testing.T) {
	denied := errors.New("account not admitted")
	read := func(context.Context, string, sb.DouyinCreatorWorksRequest, func() error) (sb.DouyinCreatorWorksPage, error) {
		return sb.DouyinCreatorWorksPage{Account: "new", PageKey: "page", Works: []sb.DouyinCreatorWork{{ID: "1"}}}, nil
	}
	allow := func() error { return nil }
	result, works, _, err := (Cursor{}).ReadPage(t.Context(), t.Context(), read, "profile", allow, allow, func(err error) error { return err }, func(account string) error {
		if account != "new" {
			t.Fatal(account)
		}
		return denied
	})
	if !errors.Is(err, denied) || result.Account != "" || len(result.Works) != 0 || len(works) != 0 {
		t.Fatal(result, works, err)
	}
}
