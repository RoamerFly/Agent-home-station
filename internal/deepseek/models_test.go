package deepseek

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestModelCatalogueDoesNotGenerateOrExposeCredentials(t *testing.T) {
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer synthetic-key" {
			t.Error("wrong catalogue request")
		}
		w.Write([]byte(`{"data":[{"id":"model-z"},{"id":"deepseek-flash"},{"id":"model-z"}]}`))
	}))
	defer server.Close()
	c := &Client{endpoint: server.URL + "/v1/chat/completions", key: "synthetic-key", http: server.Client(), onUsage: func(Usage) { t.Error("catalogue generated tokens") }}
	ids, err := c.Models(context.Background())
	if err != nil || !reflect.DeepEqual(ids, []string{"deepseek-flash", "model-z"}) || calls != 1 {
		t.Fatal(ids, err, calls)
	}
}

func TestModelRejectsReflectedCredentialBeforeUse(t *testing.T) {
	const key = "synthetic-connected-credential"
	for _, message := range []string{
		`{"content":"Bearer synthetic-connected-credential"}`,
		`{"content":"ok","reasoning_content":"synthetic-connected-credential"}`,
		`{"tool_calls":[{"function":{"name":"test","arguments":"{\"text\":\"synthetic-connected-credential\"}"}}]}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"usage":{"prompt_tokens":5,"completion_tokens":3},"choices":[{"finish_reason":"stop","message":` + message + `}]}`))
		}))
		var used Usage
		c := &Client{endpoint: server.URL, key: key, model: "test", http: server.Client(), onUsage: func(u Usage) { used = u }}
		answer, err := c.Chat(t.Context(), "test", []map[string]string{{"role": "user", "content": "test"}})
		server.Close()
		if err == nil || answer != "" || !used.Reported || used.Input != 5 || used.Output != 3 {
			t.Fatal("expected rejection with usage retained", err, used)
		}
	}
}
