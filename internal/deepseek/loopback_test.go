package deepseek

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

func TestLoopbackModelRequiresExplicitCompatibleClient(t *testing.T) {
	const key = "test-local-model-fixture"
	for _, addr := range []string{"http://127.0.0.1:8080/v1", "http://[::1]:8080/v1"} {
		for _, cfg := range []Config{{BaseURL: addr}, {BaseURL: addr, Compatible: true}, {BaseURL: addr, AllowLoopbackHTTP: true}} {
			if _, err := NewWithAPIKey(cfg, key); err == nil {
				t.Fatal("accepted implicit HTTP", addr)
			}
		}
		if _, err := NewWithAPIKey(Config{BaseURL: addr, Compatible: true, AllowLoopbackHTTP: true}, key); err != nil {
			t.Fatal(err)
		}
	}
	for _, addr := range []string{"http://example.com:8080", "http://localhost:8080", "http://127.0.0.1", "http://127.0.0.1:0", "http://127.0.0.1:65536", (&url.URL{Scheme: "http", Host: "example.com:8888", User: url.UserPassword("127.0.0.1", "80")}).String(), "http://192.168.0.1:8080", "http://0.0.0.0:8080", "http://[::]:1234", (&url.URL{Scheme: "http", Host: "127.0.0.1:8000", User: url.User("fixture")}).String(), "http://127.0.0.1:8000/v1?token=x"} {
		if _, err := NewWithAPIKey(Config{BaseURL: addr, Compatible: true, AllowLoopbackHTTP: true}, key); err == nil {
			t.Fatal("accepted non-local or ambiguous address", addr)
		}
	}
}

func TestLoopbackModelCatalogueRejectsRedirect(t *testing.T) {
	const key = "test-local-model-fixture"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("missing local credential")
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Write([]byte(`{"data":[{"id":"example"}]}`))
		case "/v2/models":
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		default:
			t.Error("unexpected path or redirect")
		}
	}))
	defer server.Close()
	for _, version := range []string{"/v1", "/v2"} {
		c, err := NewWithAPIKey(Config{BaseURL: server.URL + version, Compatible: true, AllowLoopbackHTTP: true}, key)
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseIdleConnections()
		models, err := c.Models(t.Context())
		if version == "/v1" && (err != nil || !slices.Equal(models, []string{"example"})) || version == "/v2" && err == nil {
			t.Fatal(version, models, err)
		}
	}
}
