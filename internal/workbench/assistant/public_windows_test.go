package assistant

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"wechat-bot/internal/publicbridge"
)

func TestPublicChatSession(t *testing.T) {
	base := os.Getenv("AHS_PUBLIC_PREVIEW_ROOT")
	if base == "" {
		t.Skip("extract web-search and share-reader to publictools")
	}
	ctx := t.Context()
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(raw), publicbridge.Share) || !strings.Contains(string(raw), publicbridge.Web) || strings.Contains(string(raw), "server_write") || strings.Contains(string(raw), "python_sha256") {
					t.Error("unexpected public chat tools")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"share","type":"function","function":{"name":"public_share","arguments":"{\"url\":\"https://channels.weixin.qq.com/test\"}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if !strings.Contains(string(raw), "wechat_channels_requires_wechat") {
					t.Error("missing anonymous reader boundary")
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"checked"},"finish_reason":"stop"}]}`)
			}))
			defer srv.Close()
			s := &reviewer{New(t.TempDir(), app), chatFixture{}, ctx}
			s.ProjectTools = filepath.Join(base, "publictools")
			cfg, err := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Model: "fixture", Base: srv.URL + "/v1", Thinking: "off"}}, false)
			if err != nil {
				t.Fatal(err)
			}
			q := chatRequest{Action: "history", Account: "101", Login: "r1", Revision: cfg.Revision}
			page, e := s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			req := publicRequest{Action: "inspect", Account: q.Account, Login: q.Login, Revision: q.Revision, Scope: page.Scope}
			view, e := s.publicAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			approved := view.(publicbridge.Readers)
			req.Readers = approved
			req.Action = "grant"
			req.Readers.Share.Python = "different"
			if _, e = s.publicAction(ctx, chatFixture{}, req); e == nil {
				t.Fatal("changed runtime approved")
			}
			req.Readers = approved
			v, e := s.publicAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			q.Public = v.(map[string]string)["public"]
			active, e := s.chat(ctx, chatFixture{}, q)
			if e != nil || active.Scope == page.Scope {
				t.Fatal("missing isolation", e)
			}
			q.Action, q.Scope, q.ID, q.Text = "send", active.Scope, "share", "test public reader"
			result, e := s.chat(ctx, chatFixture{}, q)
			if e != nil || calls.Load() != 2 || len(result.Items) != 2 {
				t.Fatal(e, calls.Load(), len(result.Items))
			}
			if _, e = s.publicAction(ctx, chatFixture{}, publicRequest{Action: "revoke", Public: q.Public}); e != nil {
				t.Fatal(e)
			}
			q.ID = "after"
			if _, e = s.chat(ctx, chatFixture{}, q); e == nil || calls.Load() != 2 {
				t.Fatal("revoked public chat")
			}
		})
	}
}
