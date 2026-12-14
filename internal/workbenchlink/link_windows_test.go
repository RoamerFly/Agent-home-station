package workbenchlink

import (
	"bytes"
	"net/http/httptest"
	"reflect"
	"testing"
	"wechat-bot/internal/deepseek"
)

func TestApplicationIsolation(t *testing.T) {
	base := t.TempDir()
	b, e := Publish(base, 1234)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := LoadFor(base, "douyin"); e == nil {
		t.Fatal("shared approval")
	}
	d, e := PublishFor(base, "douyin", 1235)
	if e != nil {
		t.Fatal(e)
	}
	if loaded, e := Load(base); e != nil || loaded != b || b.Key == d.Key {
		t.Fatal("overwritten grant")
	}
	if loaded, e := LoadFor(base, "douyin"); e != nil || loaded != d {
		t.Fatal("wrong grant")
	}
	if Bind(base, "first") != nil || BindFor(base, "douyin", "second") != nil || !Current(base, "first") || CurrentFor(base, "douyin", "first") {
		t.Fatal("revision crossed apps")
	}
	if BindFor(base, "douyin", "") != nil || CurrentFor(base, "douyin", "second") || !Current(base, "first") {
		t.Fatal("wrong scope revoked")
	}
	if _, e := PublishFor(base, "unknown", 1235); e == nil {
		t.Fatal("unexpected app")
	}
	// Check authenticated labels even with an identical key.
	packet, e := b.seal("bilibili:request", Request{ID: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	d.Key = b.Key
	if _, e := d.Read(bytes.NewReader(packet)); e == nil {
		t.Fatal("accepted another app's message")
	}
}

func TestSessionAndMessageIsolation(t *testing.T) {
	base := t.TempDir()
	if _, e := Load(base); e == nil {
		t.Fatal("unexpected approval")
	}
	first, err := Publish(base, 1234)
	if err != nil {
		t.Fatal(err)
	}
	current, err := Load(base)
	if err != nil || current != first {
		t.Fatal("grant unavailable")
	}
	req := Request{ID: "example", Operation: "draft", Comment: Comment{Message: "private text", OwnerNote: "private note", DynamicText: "synthetic dynamic"}}
	packet, err := first.seal("bilibili:request", req)
	if err != nil || bytes.Contains(packet, []byte(req.Comment.Message)) || bytes.Contains(packet, []byte(req.Comment.OwnerNote)) || bytes.Contains(packet, []byte(req.Comment.DynamicText)) {
		t.Fatal("request protection failed")
	}
	if got, e := current.Read(bytes.NewReader(packet)); e != nil || !reflect.DeepEqual(got, req) {
		t.Fatal("invalid transfer")
	}
	visual := Request{ID: "visual", Operation: "comment-vision", Frames: []deepseek.Image{{MIME: "image/jpeg", Data: []byte("private pixels")}}}
	encrypted, e := first.seal("bilibili:request", visual)
	if e != nil || bytes.Contains(encrypted, []byte("private pixels")) {
		t.Fatal("raw pixels")
	}
	if got, e := current.Read(bytes.NewReader(encrypted)); e != nil || !reflect.DeepEqual(got, visual) {
		t.Fatal("visual exchange")
	}
	next, err := Publish(base, 1234)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := next.Read(bytes.NewReader(packet)); e == nil {
		t.Fatal("session crossed")
	}
	packet[0] ^= 1
	if _, e := first.Read(bytes.NewReader(packet)); e == nil {
		t.Fatal("changed payload accepted")
	}
	w := httptest.NewRecorder()
	first.Write(w, req, Reply{Text: "synthetic response"})
	var result Reply
	if first.open("bilibili:reply:different", w.Body, &result) == nil {
		t.Fatal("reply crossed requests")
	}
}
