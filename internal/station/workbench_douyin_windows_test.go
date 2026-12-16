package station

import (
	"testing"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/workbenchlink"
)

func TestWorkbenchDouyinText(t *testing.T) {
	for _, op := range []string{"draft", "status", "review-context"} {
		if !douyinTextRequest(workbenchlink.Request{Operation: op}) {
			t.Fatal(op)
		}
	}
	q := workbenchlink.Request{Operation: "chat", Chat: &workbenchlink.ChatInput{Tools: []mcptools.Tool{{Name: "douyin_works"}, {Name: "douyin_comments"}}}}
	if !douyinTextRequest(q) {
		t.Fatal("missing chat")
	}
	q.Chat.Tools[0].Name = "server_read"
	if !douyinTextRequest(q) {
		t.Fatal("application file query rejected")
	}
	for _, name := range []string{"public_web", "public_share"} {
		q.Chat.Tools[0].Name = name
		if !douyinTextRequest(q) {
			t.Fatal(name)
		}
	}
	q.Chat.Tools[0].Name = "server_execute"
	if douyinTextRequest(q) {
		t.Fatal("unexpected process tool")
	}
	q.Chat.Tools[0].Name = "bilibili_videos"
	for _, v := range []workbenchlink.Request{q, {Operation: "chat"}, {Operation: "work-audio"}, {Operation: "comment-vision"}, {Operation: "draft", Chat: q.Chat}, {Operation: "draft", Comment: workbenchlink.Comment{OwnerNote: "private"}}, {Operation: "draft", Audio: []byte("test")}} {
		if douyinTextRequest(v) {
			t.Fatal(v.Operation)
		}
	}
}
