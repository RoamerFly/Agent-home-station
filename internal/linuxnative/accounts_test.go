package linuxnative

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccountsUseIndependentIdentityCaches(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("identity lookup wrote native state")
			http.Error(w, "denied", 405)
			return
		}
		id := "test"
		if strings.Contains(r.URL.Path, "/other/") {
			id = "other"
		}
		var body any
		switch {
		case r.URL.Path == "/v1/accounts":
			body = map[string]any{"items": []map[string]any{{"id": "test", "alias": "primary", "connection": "online", "token": "not-exported"}}}
		case strings.HasSuffix(r.URL.Path, "/threads/filehelper/messages"):
			body = map[string]any{"items": []map[string]any{{"id": "out", "threadId": "filehelper", "direction": "outgoing", "senderId": "same-self", "type": 1}}}
		case strings.HasSuffix(r.URL.Path, "/contacts/same-self"):
			body = map[string]any{"id": "same-self", "nickname": id + "的昵称"}
		default:
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(body)
	}))
	defer server.Close()
	first := testSender(t, server.URL)
	second, err := first.ForAccount("other")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Sender{first, second, first} {
		name, err := s.DisplayName(context.Background())
		if err != nil || name != s.Account()+"的昵称" {
			t.Fatal("nickname cache crossed accounts", name, err)
		}
	}
	list, err := first.Accounts(context.Background())
	b, _ := json.Marshal(list)
	if err != nil || strings.Contains(string(b), "token") {
		t.Fatal("account metadata leaked fields", err)
	}
	for _, id := range []string{"../other", "bad/path", ""} {
		if _, err := first.ForAccount(id); err == nil {
			t.Fatal("unsafe account accepted", id)
		}
	}
}

func TestRetainedControlsDoNotChangeNativeConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected mutation")
		}
		w.Write([]byte(`{"authenticated":true,"connection":"online","incomingTransport":"native_push","pendingCursorProjection":true,"syncProgress":{"firstUnverified":1,"retainedDay":2,"lastRetained":7,"requests":3,"requestVersions":2,"gameStored":4,"gameLive":0,"gameRemoved":1},"syncReview":{"blocked":1,"retained":3,"queue":0,"pending":1,"partial":2,"deferred":1}}`))
	}))
	defer server.Close()
	s, err := testSender(t, server.URL).Status(context.Background())
	if err != nil || !s.Authenticated || s.Connection != "online" || s.IncomingTransport != "native_push" || s.SyncReview == nil {
		t.Fatal(err, s)
	}
	v := s.SyncReview
	if g := v.Progress; g == nil || g.Requests == nil || *g.Requests != 3 || g.RequestVersions == nil || *g.RequestVersions != 2 || g.GameLive == nil || *g.GameLive != 0 || g.GameStored == nil || *g.GameStored != 4 || g.GameRemoved == nil || *g.GameRemoved != 1 {
		t.Fatal("notice statistics missing")
	}
	if v.Blocked == nil || *v.Blocked != 1 || v.Progress == nil || v.Progress.FirstUnverified == nil || *v.Progress.FirstUnverified != 1 || v.Progress.RetainedDay == nil || *v.Progress.RetainedDay != 2 || v.Progress.LastRetained == nil || *v.Progress.LastRetained != 7 {
		t.Fatal(v)
	}
	if v.Retained == nil || *v.Retained != 3 || v.Queue == nil || *v.Queue != 0 || v.CursorPending == nil || !*v.CursorPending || v.Pending != 1 {
		t.Fatal(v)
	}
}
