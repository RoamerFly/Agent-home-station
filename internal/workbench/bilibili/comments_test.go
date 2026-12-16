package bilibili

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"
)

func TestCommentPageAndOfflineRoundTrip(t *testing.T) {
	const id = "99000000000000001234"
	s := Snapshot{Checked: 123, Roots: []map[string]any{
		{"rpid_str": id, "ctime": "5", "like": "4", "member": map[string]any{"uname": "示例", "avatar_url": "omit"}, "content": map[string]any{"message": "文本", "image_urls": []string{"omit"}}},
		{"rpid_str": "2", "ctime": "8", "like": "5", "action": "1"},
		{"rpid_str": "3", "ctime": "20", "like": "9", "extra": "omit"},
	}, Threads: map[string][]map[string]any{
		id:  {{"rpid_str": "4", "parent_str": id, "root_str": id}, {"rpid_str": "5"}},
		"3": {{"rpid_str": "6"}},
	}, Deleted: map[string]bool{"3": true, "5": true}, Liked: map[string]bool{id: true, "2": true}, Unliked: map[string]bool{"2": true}}
	f, err := s.Export("BV1GJ411x7h7")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(f)
	if len(f.Comments) != 3 || f.Comments[0].Author != "示例" || f.Comments[0].Message != "文本" || bytes.Contains(data, []byte("omit")) || s.Roots[0]["like"] != "4" {
		t.Fatal(string(data))
	}
	for _, q := range []Query{{Sort: "hot", Page: 1, PageSize: 1}, {Sort: "time", Page: 1, PageSize: 1}, {Root: id, Page: 1, PageSize: 500}, {Page: math.MaxInt, PageSize: math.MaxInt}} {
		live, err := s.Page(q, nil)
		if err != nil {
			t.Fatal(err)
		}
		offline, err := ReadPage(bytes.NewReader(data), q)
		if err != nil {
			t.Fatal(err)
		}
		for _, out := range []map[string]any{live, offline} {
			rows := out["replies"].([]map[string]any)
			page := out["page"].(map[string]int)
			if page["size"] != q.PageSize || page["number"] != q.Page {
				t.Fatal(page)
			}
			if q.Page == math.MaxInt {
				if len(rows) != 0 || page["next_page"] != 0 {
					t.Fatal(out)
				}
				continue
			}
			if len(rows) != 1 {
				t.Fatal(out)
			}
			if q.Root != "" {
				if rows[0]["rpid_str"] != "4" || out["root"] == nil || page["count"] != 1 {
					t.Fatal(out)
				}
				continue
			}
			want, likes := "2", "4"
			if q.Sort == "hot" {
				want, likes = id, "5"
			}
			if rows[0]["rpid_str"] != want || field(rows[0]["like"]) != likes || page["next_page"] != 2 || page["count"] != 2 {
				t.Fatal(out)
			}
		}
	}
}

func TestRejectMalformedOfflineComments(t *testing.T) {
	base := OfflineComments{Version: 1, Application: "bilibili", BVID: "BV1GJ411x7h7", SyncedAt: 10}
	for _, rows := range [][]Comment{nil, {{ID: "1"}, {ID: "1"}}, {{ID: "2", Root: "1"}}, {{ID: "1"}, {ID: "2"}, {ID: "3", Root: "1", Parent: "2"}}} {
		base.Comments = rows
		if base.validate() == nil {
			t.Fatal(rows)
		}
	}
	f, err := (Snapshot{Closed: true, Checked: 1}).Export(base.BVID)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(f)
	q := Query{Page: 1, PageSize: 10}
	if out, err := ReadPage(bytes.NewReader(data), q); err != nil || out["comments_closed"] != true {
		t.Fatal(out, err)
	}
	for _, bad := range [][]byte{append(data, []byte("{}")...), bytes.Replace(data, []byte("{"), []byte("{\"secret\":true,"), 1), bytes.Replace(data, []byte("bilibili"), []byte("douyin"), 1)} {
		if _, err := ReadPage(bytes.NewReader(bad), q); err == nil {
			t.Fatal("unexpected success")
		}
	}
}
