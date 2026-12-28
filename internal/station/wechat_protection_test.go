package station

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWechatProtectionSummary(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"active":2,"issues":1,"missed":3,"private":"synthetic"}`, `{"active":2,"issues":1,"missed":3}`},
		{`{"active":-1}`, "null"},
		{`{}`, "null"},
		{`null`, "null"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/api/wechat/protection-summary" {
				t.Errorf("unexpected request %s", r.URL.Path)
			}
			fmt.Fprint(w, tc.body)
		}))
		s := &localProjectTools{home: &localHomeService{dataDir: t.TempDir()}, legacyClient: &legacyToolClient{client: server.Client(), base: server.URL}}
		raw, err := json.Marshal(s.wechatProtectionSummary(t.Context()))
		server.Close()
		if err != nil || string(raw) != tc.want {
			t.Fatal(string(raw), err)
		}
	}
}
