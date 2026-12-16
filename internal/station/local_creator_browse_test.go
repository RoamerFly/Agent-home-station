package station

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wechat-bot/internal/workbench/bilibili"
)

func TestBiliBrowseReadsSQLiteWithoutPlatformAndKeepsLastGoodSync(t *testing.T) {
	f := localChatFixture(t)
	const work = "BV1GJ411x7h7"
	calls := 0
	shortPage := false
	b := ownBiliFixture(t, func(r *http.Request) string {
		calls++
		switch r.URL.Path {
		case "/x/space/wbi/arc/search":
			return `{"code":0,"data":{"page":{"count":1},"list":{"vlist":[{"bvid":"BV1GJ411x7h7","aid":42,"mid":123,"title":"示例作品"}]}}}`
		case "/x/v2/reply":
			if shortPage {
				return `{"code":0,"data":{"page":{"count":2},"replies":[{"rpid":222,"oid":42,"type":1,"root":0,"mid":333,"rcount":0}]}}`
			}
			return `{"code":0,"data":{"page":{"count":2},"replies":[{"rpid":100,"oid":42,"type":1,"root":0,"mid":200,"ctime":10,"like":15,"rcount":1,"content":{"message":"较热门"}},{"rpid":101,"oid":42,"type":1,"root":0,"mid":500,"rcount":0,"ctime":20,"like":1,"content":{"message":"较新"}}]}}`
		case "/x/v2/reply/reply":
			return `{"code":0,"data":{"page":{"count":1},"root":{"rpid":100,"oid":42,"type":1,"root":0,"mid":200},"replies":[{"rpid":102,"oid":42,"type":1,"root":100,"parent":100,"ctime":30,"content":{"message":"楼中楼"}}]}}`
		default:
			t.Fatalf("unexpected platform request: %s", r.URL.Path)
			return ""
		}
	})
	raw, _ := json.Marshal(biliSavedSession{MID: "123", Cookie: b.cookie()})
	if err := os.WriteFile(filepath.Join(b.dir, "session.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	request := func(b *biliWorkbench, action, mode, order, root string) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/browse", nil).WithContext(t.Context())
		b.browse(rec, req, f.handler.home, biliWorkbenchInput{Kind: "video", Action: action, CacheMode: mode, Sort: order,
			AccountMID: "123", BVID: work, Root: root, Page: 1, PageSize: 1})
		var result map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != 200 {
			t.Fatalf("unexpected browse response %d: %s", rec.Code, rec.Body.String())
		}
		return result
	}
	if out := request(b, "works", "local", "", ""); out["not_synced"] != true || calls != 0 {
		t.Fatalf("cache miss requested the platform: %v calls=%d", out, calls)
	}
	if out := request(b, "works", "sync", "", ""); out["not_synced"] != false || calls != 1 {
		t.Fatalf("catalog not persisted: %v calls=%d", out, calls)
	}
	if out := request(b, "comments", "sync", "hot", ""); out["not_synced"] != false || calls != 3 {
		t.Fatalf("comment snapshot not persisted: %v calls=%d", out, calls)
	}
	cold := &biliWorkbench{dir: b.dir}
	if out := request(cold, "works", "local", "", ""); len(out["items"].([]any)) != 1 || cold.catalogWork(cold.cookie(), "123", work).aid != "42" {
		t.Fatalf("catalog could not be reopened: %v", out)
	}
	for order, id := range map[string]string{"hot": "100", "time": "101"} {
		out := request(cold, "comments", "local", order, "")
		if row := biliMap(out["replies"].([]any)[0]); row["rpid_str"] != id {
			t.Fatalf("sort %s selected wrong row: %v", order, row)
		}
	}
	if out := request(cold, "thread", "local", "", "100"); len(out["replies"].([]any)) != 1 {
		t.Fatalf("saved thread lost: %+v", out)
	}
	file := request(cold, "export-comments", "local", "", "")["file"]
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	thread, err := bilibili.ReadPage(bytes.NewReader(data), bilibili.Query{Root: "100", Page: 1, PageSize: 5})
	if err != nil || len(thread["replies"].([]map[string]any)) != 1 || calls != 3 {
		t.Fatalf("export %v: %s", err, data)
	}
	for _, args := range [][3]string{{"local", "", work}, {"local", "124", work}, {"sync", "123", work}, {"local", "123", "BV1GJ411x7h8"}} {
		rec := httptest.NewRecorder()
		cold.browse(rec, httptest.NewRequest(http.MethodPost, "/browse", nil), f.handler.home, biliWorkbenchInput{Kind: "video", Action: "export-comments", CacheMode: args[0], AccountMID: args[1], BVID: args[2]})
		if rec.Code != 400 && rec.Code != 409 || bytes.Contains(rec.Body.Bytes(), []byte("楼中楼")) || calls != 3 {
			t.Fatalf("unexpected export %d %s", rec.Code, rec.Body.String())
		}
	}
	shortPage = true
	if out := request(b, "comments", "sync", "time", ""); biliString(out["sync_warning"]) == "" || biliMap(out["replies"].([]any)[0])["rpid_str"] != "101" || calls != 4 {
		t.Fatalf("short refresh replaced SQLite snapshot: %+v calls=%d", out, calls)
	}
	shortPage = false
	b.throttlePlatform(time.Now(), 412, "")
	out := request(b, "comments", "sync", "time", "")
	if biliString(out["sync_warning"]) == "" || len(out["replies"].([]any)) != 1 {
		t.Fatalf("failed refresh did not retain the last snapshot: %+v", out)
	}
}
