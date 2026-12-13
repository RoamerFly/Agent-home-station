package station

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"wechat-bot/internal/companion"
)

func TestLocalChatClearAndCompressUseOnlyLocalScope(t *testing.T) {
	f := localChatFixture(t)
	store, in, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	config := localConversationConfig("")
	for index := range 30 {
		in.TraceID = fmt.Sprintf("synthetic-%02d", index)
		in.Text = fmt.Sprintf("local message %02d", index)
		if err := store.Observe(in, config, time.Now().Add(time.Duration(index)*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	other := companion.Input{Channel: "wechat", Account: in.Account, Thread: "other-group", Sender: "member", TraceID: "other-message", Text: "keep other application memory"}
	if err := store.Observe(other, config, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/api/local/chat/clear", "/api/local/chat/compress"} {
		if code, _ := f.request("POST", route+"?app_id=douyin", map[string]any{}, true); code != 400 {
			t.Fatal("workbench query changed main chat", code)
		}
		if code, _ := f.request("POST", route, map[string]any{"app_id": "bilibili"}, true); code != 400 {
			t.Fatal("workbench body changed main chat", code)
		}
	}
	// A manual operation cannot race the response or a background follow-up.
	f.handler.chat.turn.Lock()
	for _, route := range []string{"/api/local/chat/clear", "/api/local/chat/compress"} {
		if code, _ := f.request("POST", route, map[string]any{}, true); code != http.StatusConflict {
			t.Fatalf("%s bypassed active turn: %d", route, code)
		}
	}
	f.handler.chat.turn.Unlock()
	if code, _ := f.request("POST", "/api/local/chat/clear", map[string]any{}, false); code != http.StatusForbidden {
		t.Fatal("clear bypassed CSRF", code)
	}
	modelCalls := 0
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(context.Context, string, []map[string]string) (string, error) {
			modelCalls++
			return `{"version":1,"people":[],"topics":[],"current_focus":"","media":[],"pending_tasks":[],"preferences":[],"corrections":[]}`, nil
		}), nil
	}
	code, compressed := f.request("POST", "/api/local/chat/compress", map[string]any{}, true)
	if code != http.StatusOK || compressed["status"] != "compressed" || compressed["compressed_now"] != float64(6) || compressed["recent_remaining"] != float64(24) || modelCalls != 1 {
		t.Fatalf("compression: %d %#v model calls=%d", code, compressed, modelCalls)
	}
	if code, again := f.request("POST", "/api/local/chat/compress", map[string]any{}, true); code != http.StatusOK || again["status"] != "unchanged" || modelCalls != 1 {
		t.Fatalf("repeat compression: %d %#v model calls=%d", code, again, modelCalls)
	}
	if code, cleared := f.request("POST", "/api/local/chat/clear", map[string]any{}, true); code != http.StatusOK || cleared["cleared_messages"] != float64(30) {
		t.Fatalf("clear: %d %#v", code, cleared)
	}
	if code, history := f.request("GET", "/api/local/chat", nil, true); code != http.StatusOK || len(history["items"].([]any)) != 0 {
		t.Fatalf("history after clear: %d %#v", code, history)
	}
	if scope, err := store.Read(companion.ScopeID(other.Channel, other.Account, other.Thread), config, time.Now()); err != nil || len(scope.Messages) != 1 {
		t.Fatal("cleared another application scope", scope, err)
	}
	if code, cleared := f.request("POST", "/api/local/chat/clear", map[string]any{}, true); code != http.StatusOK || cleared["cleared_messages"] != float64(0) {
		t.Fatalf("repeat clear: %d %#v", code, cleared)
	}
}
