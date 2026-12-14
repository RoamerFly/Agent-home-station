package station

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/workbench/wechatcoord"
)

func TestWechatHandoffHistoryOffline(t *testing.T) {
	host := t.TempDir()
	const account = "one"
	id := wechatapp.ConnectionID(account)
	worker := filepath.Join(stationApplicationsDir(host), "wechat", "workers", id)
	current, previous := strings.Repeat("A", 26), strings.Repeat("B", 26)
	save := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	binding, _ := json.Marshal(wechatcoord.Binding{Digest: strings.Repeat("b", 64), Epoch: current})
	save(filepath.Join(worker, "execution-binding"), string(binding))
	const initial = `{"version":2,"account":"one","server":"dataset","deliveries":[{"key":"a","id":"job-a","thread":"room","state":"accepted","server_id":"111","input":{"account":"one","thread":"room","text":"private text"}},{"key":"b","id":"job-b","thread":"room","state":"accepted","server_id":"112","input":{"account":"one","thread":"room"}}]}`
	queue := filepath.Join(worker, "queue")
	save(filepath.Join(queue, "messages-v2.json"), initial)
	save(filepath.Join(queue, "login-"+previous, "messages-v2.json"), strings.Replace(initial, `"a"`, `"a2"`, 1))
	save(filepath.Join(queue, "login-"+strings.Repeat("D", 26), "messages-v2.json"), strings.ReplaceAll(initial, "one", "foreign"))
	save(filepath.Join(queue, "login-invalid", "messages-v2.json"), initial)
	f := newLocalHomeFixture(t, host, t.TempDir())
	path := "/api/apps/wechat/connections/" + id + "/delivery-history"
	read := func(route string, want int) map[string]any {
		t.Helper()
		code, row := f.request("GET", route, nil, false)
		if code != want {
			t.Fatalf("GET %s got %d %v", route, code, row)
		}
		raw, _ := json.Marshal(row)
		for _, s := range []string{"private text", "login-", current, previous, "foreign", "dataset"} {
			if strings.Contains(string(raw), s) {
				t.Fatalf("exposed internal content %s", s)
			}
		}
		return row
	}
	read(path, 401)
	f.login()
	connections := read("/api/apps/wechat/connections", 200)["items"].([]any)
	if len(connections) != 1 || connections[0].(map[string]any)["id"] != id {
		t.Fatal("offline connection missing without active queue", connections)
	}
	save(filepath.Join(queue, "login-"+current, "messages-v2.json"), strings.Replace(initial, `"a"`, `"live"`, 1))
	index := read(path, 200)
	rows := index["batches"].([]any)
	if len(rows) != 2 || index["skipped"] != float64(1) {
		t.Fatal("wrong selection", index)
	}
	seen := map[string]bool{}
	for _, entry := range rows {
		batch := entry.(map[string]any)["id"].(string)
		endpoint := path + "?batch=" + batch + "&limit=1"
		p := read(endpoint, 200)
		item := p["items"].([]any)[0].(map[string]any)
		key := item["idempotency_key"].(string)
		seen[key] = true
		if item["lookup"] != "handoff_snapshot" || item["state"] != "accepted" || item["server_id"] != "111" || p["next_after"] != key {
			t.Fatal("lost original receipt", p)
		}
		more := read(endpoint+"&after="+key, 200)
		if more["items"].([]any)[0].(map[string]any)["idempotency_key"] != "b" || more["snapshot"] != p["snapshot"] || more["next_after"] != nil {
			t.Fatal("wrong continuation", more)
		}
		req, _ := http.NewRequest("POST", f.server.URL+endpoint, nil)
		req.Header.Set("X-CSRF-Token", f.csrf)
		res, err := f.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 404 && res.StatusCode != 405 {
			t.Fatal("history exposed write action", res.StatusCode)
		}
	}
	if !seen["a"] || !seen["a2"] {
		t.Fatal("history leaked or combined current records", seen)
	}
	read(path+"?batch=../other", 400)
	read(path+"?batch="+strings.Repeat("d", 64), 404)
	read(path+"?limit=0", 400)
	if f.handler.chat.wechat != nil {
		t.Fatal("offline history activated a worker")
	}
}
