package station

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"testing"
)

func TestBiliThreadReplyAfterPartialRead(t *testing.T) {
	var fault string
	var posts, claims int
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		case "/x/v2/reply/reply":
			q := r.URL.Query()
			page, _ := strconv.Atoi(q.Get("pn"))
			if q.Get("ps") != "20" || q.Get("root") != "100" || q.Get("type") != "1" || q.Get("oid") != "42" || page < 1 || page > 2 {
				t.Fatalf("wrong query %v", q)
			}
			root := map[string]any{"oid": 42, "type": 1, "rpid": 100, "root": 0, "mid": 777}
			meta := map[string]any{"count": 21, "num": page}
			var children []map[string]any
			for i := 1 + (page-1)*20; i <= min(page*20, 21); i++ {
				row := map[string]any{"oid": 42, "type": 1, "rpid": 100 + i, "root": 100, "parent": 100, "mid": 888}
				if i == 21 {
					row["mid"] = 123
					row["content"] = map[string]any{"message": "重复正文"}
					switch fault {
					case "missing page":
						return `{"code":12006}`
					case "short":
						continue
					case "no total":
						delete(meta, "count")
					case "changed total":
						meta["count"] = 20
					case "wrong page":
						meta["num"] = 1
					case "changed author":
						root["mid"] = 888
					case "duplicate":
						row["rpid"] = 101
					case "foreign":
						row["oid_str"] = "43"
					case "unknown author":
						delete(row, "mid")
					}
				}
				children = append(children, row)
			}
			raw, _ := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"page": meta, "root": root, "replies": children}})
			return string(raw)
		case "/x/v2/reply/add":
			posts++
			return `{"code":0,"data":{"rpid":888}}`
		}
		t.Fatalf("unexpected %s", r.URL.Path)
		return ""
	})
	in := biliWorkbenchInput{Action: "reply", Kind: "video", BVID: "BV1GJ411x7h7", Root: "100", RequestID: "partial-manual", Message: "重复正文", beforeWrite: func() error { claims++; return nil }}
	for _, fault = range []string{"short", "no total", "changed total", "wrong page", "changed author", "duplicate", "foreign", "missing page", "unknown author"} {
		out, err := b.execute(t.Context(), in)
		if err != nil || biliMap(out)["state"] != "not_submitted" || biliMap(out)["target_unavailable"] == true || posts != 0 || claims != 0 {
			t.Fatalf("%s: %v %v claims=%d posts=%d", fault, out, err, claims, posts)
		}
		if _, err := os.Stat(b.operationReceiptPath(in.RequestID)); !os.IsNotExist(err) {
			t.Fatalf("%s claimed request: %v", fault, err)
		}
	}
	fault = ""
	out, err := b.execute(t.Context(), in)
	if err != nil || biliMap(out)["state"] != "accepted" || biliMap(out)["matched"] != true || biliMap(biliMap(out)["result"])["already_replied"] != true || posts != 0 || claims != 0 {
		t.Fatalf("second page match %v %v", out, err)
	}
	in.RequestID = "second-manual"
	in.Message = "补充一条"
	for range 2 {
		out, err = b.execute(t.Context(), in)
		if err != nil || biliMap(out)["state"] != "accepted" || posts != 1 || claims != 1 {
			t.Fatalf("manual followup %v %v claims=%d posts=%d", out, err, claims, posts)
		}
	}
}
