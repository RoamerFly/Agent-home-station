package station

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wechat-bot/internal/billing"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
)

const emptyChatSummary = `{"version":1,"people":[],"topics":[],"current_focus":"","media":[],"pending_tasks":[],"preferences":[],"corrections":[]}`

func seedLocalCompression(t *testing.T, f *localHomeFixture) func() companion.Scope {
	t.Helper()
	store, in, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	config := localConversationConfig("")
	for i := range 30 {
		in.TraceID = fmt.Sprintf("test-%d", i)
		in.Text = fmt.Sprintf("source %d", i)
		if err := store.Observe(in, config, time.Now().Add(time.Duration(i)*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	return func() companion.Scope {
		scope, err := store.Read(companion.ScopeID(in.Channel, in.Account, in.Thread), config, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return scope
	}
}

func TestLocalCompressionAuthority(t *testing.T) {
	for _, action := range []string{"logout", "rotate", "repair", "neutral"} {
		t.Run(action, func(t *testing.T) {
			f := localChatFixture(t)
			read := seedLocalCompression(t, f)
			h := f.handler.chat
			var calls atomic.Int32

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 {
					t.Error("stale retry")
				}
				if r.Header.Get("Authorization") != "Bearer "+connectedTestKey {
					t.Error("wrong credential")
				}
				var input struct {
					Messages []map[string]string `json:"messages"`
				}
				if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Messages) != 2 || !strings.Contains(input.Messages[1]["content"], "source 0") {
					t.Error("wrong compression request")
				}
				reply := emptyChatSummary
				switch action {
				case "rotate", "repair":
					snapshot, viewErr := h.models.View()
					if viewErr != nil {
						t.Error(viewErr)
					}
					if _, err := h.models.Save(LocalModelInput{LocalModelSettings: snapshot, APIKey: "synthetic-rotated-compression"}); err != nil {
						t.Error(err)
					}
					if action == "repair" {
						reply = "invalid"
					}
				case "logout":
					if code, _ := f.request("POST", "/api/logout", map[string]any{}, true); code != 200 {
						t.Error(code)
					}
				}
				fmt.Fprintf(w, `{"usage":{"prompt_tokens":123,"completion_tokens":12,"prompt_cache_hit_tokens":0},"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, reply)
			}))
			defer server.Close()
			settings := defaultLocalModelSettings()
			settings.Provider, settings.BaseURL = "openai-compatible", server.URL
			var err error
			_, err = h.models.Save(LocalModelInput{LocalModelSettings: settings, APIKey: connectedTestKey})
			if err != nil {
				t.Fatal(err)
			}
			if action == "neutral" {
				if err := os.Remove(h.models.personaPath); err != nil {
					t.Fatal(err)
				}
			}
			code, row := f.request("POST", "/api/local/chat/compress", map[string]any{}, true)
			scope := read()
			if len(scope.Messages) != 30 || calls.Load() != 1 {
				t.Fatal("source or calls", len(scope.Messages), calls.Load(), code)
			}
			if action == "neutral" {
				if code != 200 || scope.CompressedCount != 6 || scope.Summary == "" {
					t.Fatal(code, row)
				}
			} else if code != 409 || scope.CompressedCount != 0 || scope.Summary != "" || row["usage"] != nil {
				t.Fatal("late result", code, row, scope.CompressedCount)
			}
			ledger, err := billing.Open(stationBillingDir(f.dir))
			if err != nil {
				t.Fatal(err)
			}
			cfg := billing.ModelConfig{Provider: settings.Provider, BaseURL: server.URL, Model: settings.Model, APIKey: connectedTestKey}
			raw, _ := json.Marshal(ledger.Snapshot(billing.ModelConfig{}))
			if ledger.Totals().Input != 123 || !strings.Contains(string(raw), billing.ModelID(cfg)) || strings.Contains(string(raw), connectedTestKey) {
				t.Fatal("original billing scope lost")
			}
		})
	}
}

func TestLocalChatLogoutDuringGeneration(t *testing.T) {
	f := localChatFixture(t)
	h := f.handler.chat
	store, in, err := h.conversation()
	if err != nil {
		t.Fatal(err)
	}
	h.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(context.Context, string, []map[string]string) (string, error) {
			if code, _ := f.request("POST", "/api/logout", map[string]any{}, true); code != 200 {
				t.Error(code)
			}
			return `{"action":"reply","messages":["late-reply"],"reason":"reply"}`, nil
		}), nil
	}
	code, row := localChatSend(f, "ended-session", "hello")
	prior, err := store.LocalConversationRequest(t.Context(), in, "ended-session")
	if code != 409 || err != nil || prior == nil || prior.Completed || row["messages"] != nil {
		t.Fatal(code, row, err)
	}
}

func TestLocalChatAttachmentScopeAndRevocation(t *testing.T) {
	f := registeredCreatorFixture(t, "douyin", "bilibili")
	h := f.handler.chat
	const content = "synthetic plaintext"
	code, row := uploadChatFixtureFile(t, f, "scoped.txt", []byte(content), true, "bilibili")
	if code != 200 {
		t.Fatal(code, row)
	}
	asset := row["attachment"].(map[string]any)
	id := asset["id"].(string)
	path := "/api/local/chat/attachments/" + id + "/download"
	if asset["download_url"] != path+"?app_id=bilibili" {
		t.Fatal(asset)
	}
	for _, suffix := range []string{"", "?app_id=douyin", "?app_id=bilibili"} {
		res, err := f.client.Get(f.server.URL + path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if (res.StatusCode == 200) != (suffix == "?app_id=bilibili") {
			t.Fatal(suffix, res.StatusCode)
		}
	}
	for _, app := range []string{"", "douyin"} {
		code, r := f.request("POST", "/api/local/chat", map[string]any{"app_id": app, "workbench": app != "", "request_id": "other-" + app, "text": "test", "attachments": []string{id}}, true)
		if code != 409 || strings.Contains(fmt.Sprint(r), f.root) {
			t.Fatal(code, r)
		}
	}
	var calls atomic.Int32
	h.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(ctx context.Context, policy string, history []map[string]string) (string, error) {
			if calls.Add(1) == 1 {
				return localToolCall(localChatAttachmentTool, map[string]any{"id": id}), nil
			}
			if !strings.Contains(fmt.Sprint(history), content) {
				t.Error("current app did not receive requested attachment")
			}
			return `{"action":"reply","messages":["ok"]}`, nil
		}), nil
	}
	code, row = f.request("POST", "/api/local/chat", map[string]any{"app_id": "bilibili", "workbench": true, "request_id": "my-upload", "text": "read", "attachments": []string{id}}, true)
	if code != 200 || calls.Load() != 2 {
		t.Fatal(code, row, calls.Load())
	}
	// Same bytes in the owner's workspace do not grant access in another request.
	code, row = uploadChatFixtureFile(t, f, "owner.txt", []byte(content), true)
	if code != 200 {
		t.Fatal(code, row)
	}
	tools := noticeToolSet(t, f, "no-upload", true)
	args, _ := json.Marshal(map[string]any{"id": id})
	if value, err := tools.Call(t.Context(), localChatAttachmentTool, args); err == nil || value != "" {
		t.Fatal("unbound attachment returned")
	}
	_, in, err := h.conversation()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.bindRequestAttachments(in, "no-upload", "读取互动通知，允许标记已读", "", "", []string{id}, localChatModelSelection{}, false); err != nil {
		t.Fatal(err)
	}
	if value, err := tools.Call(t.Context(), localChatAttachmentTool, args); err != nil || !strings.Contains(value, content) {
		t.Fatal(value, err)
	}
	_, grant, err := h.attachmentAccess(in)
	if err != nil {
		t.Fatal(err)
	}
	dataPath := filepath.Join(grant.Directory, "messages", "files", id, localAttachmentDataName("owner.txt"))
	if err := os.WriteFile(dataPath, []byte(strings.Repeat("x", len(content))), 0600); err != nil {
		t.Fatal(err)
	}
	if tools.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("changed source accepted")
	}
	if code, _ := f.request("GET", path, nil, false); code != 409 {
		t.Fatal("modified download", code)
	}
}

func TestLocalChatAttachmentMediaGrant(t *testing.T) {
	f := localChatFixture(t)
	h := f.handler.chat
	code, row := uploadChatFixtureFile(t, f, "fixture.png", []byte("\x89PNG\r\n\x1a\nsynthetic"), true)
	if code != 200 {
		t.Fatal(code, row)
	}
	id := row["attachment"].(map[string]any)["id"].(string)
	_, in, err := h.conversation()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.bindRequestAttachments(in, "media-req", "读取互动通知，允许标记已读", "", "", []string{id}, localChatModelSelection{}, false); err != nil {
		t.Fatal(err)
	}
	tools := noticeToolSet(t, f, "media-req", true)
	tools.directMedia = &deepseek.Client{}
	args, _ := json.Marshal(map[string]any{"id": id})
	ctx, clear := deepseek.WithImageSession(t.Context())
	defer clear()
	if value, err := tools.Call(ctx, localChatAttachmentTool, args); err != nil || !strings.Contains(value, "direct_image") {
		t.Fatal(value, err)
	}
	grants := h.grants.View()
	grants.Media = false
	if _, err := h.grants.Save(grants); err != nil {
		t.Fatal(err)
	}
	if tools.ValidateGenerationSources(ctx) == nil {
		t.Fatal("media accepted after revocation")
	}
	fresh := noticeToolSet(t, f, "media-req", false)
	fresh.directMedia = &deepseek.Client{}
	if value, err := fresh.Call(ctx, localChatAttachmentTool, args); err == nil || value != "" {
		t.Fatal("media read while disabled", value)
	}
}
