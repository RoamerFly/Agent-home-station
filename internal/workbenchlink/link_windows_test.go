package workbenchlink

import (
	"bytes"
	"net/http/httptest"
	"testing"
)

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
	req := Request{ID: "example", Operation: "draft", Comment: Comment{Message: "private text", OwnerNote: "private note"}}
	packet, err := first.seal("bilibili:request", req)
	if err != nil || bytes.Contains(packet, []byte(req.Comment.Message)) || bytes.Contains(packet, []byte(req.Comment.OwnerNote)) {
		t.Fatal("request protection failed")
	}
	if got, e := current.Read(bytes.NewReader(packet)); e != nil || got != req {
		t.Fatal("invalid transfer")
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
