package station

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wechat-bot/internal/companion"
)

func TestLocalMemoryResultBoundToOwnerThreadAndRevision(t *testing.T) {
	f := localChatFixture(t)
	chat := f.handler.chat
	store, in, err := chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	tools := chat.tools(store, in)
	search := json.RawMessage(`{"originals":true,"query":"fixture"}`)
	raw, err := tools.Call(t.Context(), "memory_search", search)
	if err != nil {
		t.Fatal(err)
	}
	var packet struct {
		Stamp string `json:"_memory_authorization"`
		Epoch string `json:"_memory_epoch"`
	}
	if json.Unmarshal([]byte(raw), &packet) != nil || !tools.MemoryResultAuthorized(packet.Stamp) || packet.Epoch == "" || tools.MemoryResultAuthorized("") {
		t.Fatal("invalid local memory stamp")
	}
	for _, app := range []string{"bilibili", "douyin"} {
		other := in
		other.Thread = companion.LocalCreatorThread(in.Sender, app)
		if chat.tools(store, other).MemoryResultAuthorized(packet.Stamp) {
			t.Fatal("accepted another thread's result")
		}
	}
	wrongOwner := in
	wrongOwner.Sender = "different-owner"
	wrongOwner.Thread = wrongOwner.Sender
	if _, err := chat.tools(store, wrongOwner).Call(t.Context(), "memory_search", search); err == nil {
		t.Fatal("accepted forged owner")
	}
	_, home := f.request("GET", "/api/local/home", nil, false)
	if code, _ := f.request("POST", "/api/local/home", map[string]any{"action": "pause", "revision": home["revision"]}, true); code != 200 {
		t.Fatal(code)
	}
	if tools.MemoryResultAuthorized(packet.Stamp) {
		t.Fatal("accepted stale grant")
	}
	if _, err := tools.Call(t.Context(), "memory_search", search); err != nil {
		t.Fatal("pausing files disabled local history", err)
	}
}

func TestLocalMemoryResultReachesChatAndSupportsRead(t *testing.T) {
	f := localChatFixture(t)
	calls := 0
	var eventID string
	f.handler.chat.modelFactory = func() (companion.LanguageModel, error) {
		return localModelFunc(func(_ context.Context, _ string, turns []map[string]string) (string, error) {
			calls++
			if calls == 1 {
				return `{"action":"tool","tool":"memory_search","arguments":{"originals":true,"query":"blue735","limit":1}}`, nil
			}
			var result struct {
				Tool   string `json:"tool"`
				Result string `json:"result"`
			}
			if err := json.Unmarshal([]byte(turns[len(turns)-1]["content"]), &result); err != nil {
				t.Error(err)
			}
			if calls == 2 {
				var page companion.MemoryPage
				if result.Tool != "memory_search" || json.Unmarshal([]byte(result.Result), &page) != nil || len(page.Items) != 1 || page.Items[0].Event == nil || !strings.Contains(page.Items[0].Event.Text, "blue735") {
					t.Error("search missing from model context")
					return "", context.Canceled
				}
				eventID = page.Items[0].Event.ID
				response, _ := json.Marshal(map[string]any{"action": "tool", "tool": "memory_read", "arguments": map[string]any{"event": true, "id": eventID}})
				return string(response), nil
			}
			var read struct {
				Event companion.MemoryEvent `json:"event"`
			}
			if calls != 3 || result.Tool != "memory_read" || json.Unmarshal([]byte(result.Result), &read) != nil || read.Event.ID != eventID || !strings.Contains(read.Event.Text, "blue735") {
				t.Error("original not present after read")
			}
			return `{"action":"reply","messages":["已读到原文。"],"reason":"reply"}`, nil
		}), nil
	}
	if status, _ := localChatSend(f, "memory-read", "请检索当前消息中的 blue735 并读取原文"); status != 200 || calls != 3 {
		t.Fatal(status, calls)
	}
}
