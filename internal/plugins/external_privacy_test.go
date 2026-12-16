package plugins

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExternalPrivacyJobAndPoll(t *testing.T) {
	const secret = "synthetic-private"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("missing credential")
		}
		switch r.URL.Path {
		case "/jobs":
			_, _ = w.Write([]byte(`{"task":{"id":"synthetic-private"},"state":"waiting"}`))
		case "/jobs/known":
			_, _ = w.Write([]byte(`{"state":"done","text":"display synthetic\u002dprivate","number":18446744073709551615,"other":1.2e+30}`))
		case "/jobs/known/cancel":
			_, _ = w.Write([]byte(`{"accepted":true,"debug":"synthetic-private"}`))
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	m := backgroundManifest(server.URL)
	poll := m.Tools[0]
	poll.Name = "pollonly"
	poll.Job = nil
	m.Tools = append(m.Tools, poll)
	bridge, err := NewExternalBridge([]Installed{{Manifest: m, Enabled: true, Secrets: map[string]string{"KEY": secret}}})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _ := bridge.runtime.NewJobTicket("creative__create")
	call := func(phase string) (ExternalResponse, error) {
		return bridge.Execute(t.Context(), ExternalRequest{Phase: phase, Tool: ticket.Tool, Ticket: ticket, Arguments: json.RawMessage(`{"prompt":"x"}`)})
	}
	deny := func(r ExternalResponse, e error) {
		t.Helper()
		if !errors.Is(e, errExternalPrivate) || r != (ExternalResponse{}) {
			t.Fatal("private result escaped", e)
		}
	}
	check := func(r ExternalResponse, e error) {
		t.Helper()
		data, err := base64.StdEncoding.DecodeString(r.BodyBase64)
		if e != nil || err != nil || bytes.Contains(data, []byte(secret)) || !bytes.Contains(data, []byte("display [已隐藏]")) || !bytes.Contains(data, []byte("18446744073709551615")) || !bytes.Contains(data, []byte("1.2e+30")) {
			t.Fatal("masking or precision", e, err)
		}
	}
	deny(call("start"))
	ticket.State, ticket.RemoteID = "waiting", "known"
	check(call("poll"))
	deny(call("cancel"))
	ticket.RemoteID = secret
	deny(call("poll"))
	deny(call("cancel"))
	def, _ := bridge.PollProtocol("creative__pollonly")
	req := ExternalPollRequest{Phase: "start", Tool: def.Tool.Name, Fingerprint: def.Tool.Fingerprint, Arguments: json.RawMessage(`{"prompt":"x"}`)}
	deny(bridge.ExecutePoll(t.Context(), req))
	req.Phase = "query"
	req.Initial = externalReply([]byte(`{"task":{"id":"known"}}`), "application/json")
	check(bridge.ExecutePoll(t.Context(), req))
	req.Initial = externalReply([]byte(`{"task":{"id":"synthetic\u002dprivate"}}`), "application/json")
	if _, err := bridge.ExecutePoll(t.Context(), req); err == nil || strings.Contains(err.Error(), secret) || calls.Load() != 5 {
		t.Fatal("unsafe initial response triggered a request", err, calls.Load())
	}
}

func TestExternalPrivacyReceiptsAndMedia(t *testing.T) {
	var fetches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("binary private+value"))
	}))
	defer server.Close()
	const name = "source__fetch"
	m := Manifest{ID: "source", Name: "Synthetic", Tools: []APITool{{Name: "fetch", URL: server.URL, InputSchema: schema(), TextPath: "result.text", MediaKind: "file", MediaURLPath: "asset"}}}
	bridge, err := NewExternalBridge([]Installed{{Manifest: m, Enabled: true, Secrets: map[string]string{"KEY": "private+value", "KEY2": "private+value-extended"}}})
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(" {\"result\":{\"text\":\"safe\"},\"n\":1.0e+02} \n")
	reply, err := bridge.checkedReply(name, "call", raw, "application/json")
	if err != nil || reply != externalReply(raw, "application/json") {
		t.Fatal("changed clean bytes", err)
	}
	safe, err := bridge.checkedReply(name, "call", []byte(`{"result":{"text":"private+value-extended private+value"}}`), "application/json")
	if err != nil || safe != externalReply([]byte(`{"result":{"text":"[已隐藏] [已隐藏]"}}`), "application/json") {
		t.Fatal("overlapping credentials", err)
	}
	for _, s := range []string{`{"result":{"text":"private+value","text":"clean"}}`, `{"asset":"https://example.invalid/?key=private%2Bvalue"}`, `{"private+value":"value"}`, `{"result":{"text":"private\u002bvalue"},"state":"private+value"}`, "binary\x00private+value"} {
		if _, err := bridge.checkedReply(name, "call", []byte(s), "application/octet-stream"); err == nil {
			t.Fatal("unexpected protected response")
		}
		if bridge.CheckStoredResponse(name, []byte(s), "") == nil {
			t.Fatal("unexpected protected receipt")
		}
	}
	if _, err := bridge.checkedReply(name, "call", raw, "application/json; note=private+value"); err == nil {
		t.Fatal("MIME reflection")
	}
	if bridge.CheckStoredTicket(JobTicket{Tool: name, Output: Output{Media: []MediaResult{{Base64Data: base64.StdEncoding.EncodeToString([]byte("private+value"))}}}}) == nil {
		t.Fatal("unsafe saved media accepted")
	}
	for _, path := range []string{"/asset?token=private%2Bvalue", "/clean-url"} {
		if _, err := bridge.FetchResultMedia(t.Context(), name, server.URL+path); err == nil {
			t.Fatal("unsafe media accepted")
		}
	}
	if fetches.Load() != 1 {
		t.Fatal("contacted URL containing provider credential")
	}
}
