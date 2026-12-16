package station

import (
	"strings"
	"testing"
	"wechat-bot/internal/workbenchlink"
)

func TestWorkbenchWeChatText(t *testing.T) {
	scope := strings.Repeat("a", 64)
	q := workbenchlink.Request{Operation: "review-context", WeChat: &workbenchlink.WeChatInput{Scope: scope}}
	if !wechatTextRequest(q) {
		t.Fatal("probe")
	}
	q.Operation = "wechat-text"
	q.Revision = "scope-1"
	q.ExpectedStation = "1"
	q.WeChat.Messages = []map[string]string{{"role": "user", "content": "hello"}}
	if !wechatTextRequest(q) {
		t.Fatal("text")
	}
	for _, mutate := range []func(*workbenchlink.Request){
		func(r *workbenchlink.Request) { r.WeChat.Scope = "../invalid" },
		func(r *workbenchlink.Request) { r.ExpectedStation = "" },
		func(r *workbenchlink.Request) { r.Inherit = true },
		func(r *workbenchlink.Request) { r.Audio = []byte("fake") },
		func(r *workbenchlink.Request) { r.Operation = "chat" },
		func(r *workbenchlink.Request) { r.Operation = "draft" },
		func(r *workbenchlink.Request) { r.Chat = &workbenchlink.ChatInput{} },
		func(r *workbenchlink.Request) {
			r.WeChat.Messages = []map[string]string{{"role": "tool", "content": "fake"}}
		},
		func(r *workbenchlink.Request) {
			r.WeChat.Messages = []map[string]string{{"role": "user", "content": "fake", "extra": "fake"}}
		},
	} {
		r := q
		w := *q.WeChat
		r.WeChat = &w
		mutate(&r)
		if wechatTextRequest(r) {
			t.Fatal("excess capability", r.Operation)
		}
	}
}
