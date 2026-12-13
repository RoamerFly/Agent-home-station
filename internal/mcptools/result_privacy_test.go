package mcptools

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPResultPrivacy(t *testing.T) {
	c := ServerConfig{URL: "https://example.invalid/mcp?api_key=query%2Bprivate", Env: map[string]string{"PRIVATE_TOKEN": "env-private", "MCP_SESSION_CHILD": "1"}, Headers: map[string]string{"Authorization": "Bearer auth-private", "X-Provider": "header-private", "Cookie": "session=cookie-private; sid=other-private", "Accept": "application/json"}}
	raw := json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"正文 auth\u002dprivate cookie-private other-private query+private env-private header-private before-private after-private"}],"tools":[{"description":"Bearer auth-private","name":"tool1","inputSchema":{"examples":["env-private","application/json"],"properties":{"n":{"minimum":18446744073709551615,"maximum":1.23e+27}}}}]}`)
	got, err := protectMCPResult(c, raw, "before-private", "after-private")
	if err != nil || bytes.Contains(got, []byte("private")) || bytes.Count(got, []byte("[已隐藏]")) != 10 {
		t.Fatalf("unexpected masking %s %v", got, err)
	}
	for _, v := range []string{"正文", "application/json", "18446744073709551615", "1.23e+27", `"isError":true`, "tool1"} {
		if !bytes.Contains(got, []byte(v)) {
			t.Errorf("lost %q", v)
		}
	}
	if CheckStoredMCPResult(c, raw) == nil || CheckStoredMCPResult(c, got) != nil {
		t.Fatal("old checkpoint accepted or clean checkpoint rejected")
	}
	clean := json.RawMessage("  {\"text\":\"application/json\", \"n\":1.23e+27} ")
	if out, err := protectMCPResult(c, clean); err != nil || !bytes.Equal(out, clean) {
		t.Fatal("changed clean frame", err)
	}
}

func TestMCPResultRefusesStructuralEcho(t *testing.T) {
	c := ServerConfig{Headers: map[string]string{"Authorization": "Bearer hidden-token"}}
	for _, raw := range []string{`{"tools":[{"name":"hidden-token"}]}`, `{"nextCursor":"hidden-token"}`, `{"hidden-token":1}`, `{"inputSchema":{"const":"hidden-token"}}`, `{"data":"` + base64.StdEncoding.EncodeToString([]byte("payload:hidden-token")) + `"}`, `{"text":"hidden-token","text":"safe"}`, `{} {}`} {
		if out, err := protectMCPResult(c, json.RawMessage(raw)); !errors.Is(err, errPrivateMCPResult) || out != nil {
			t.Fatal("unsafe frame accepted", raw)
		}
	}
}

func TestMCPResultErrorsHideURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/redirect", 302) }))
	defer server.Close()
	c := ServerConfig{URL: server.URL + "/rpc?token=private-query", Transport: "http"}
	var result json.RawMessage
	if err := httpRequest(t.Context(), c, "tools/list", nil, &result); err == nil || strings.Contains(err.Error(), "private-query") {
		t.Fatal("unsafe transport error", err)
	}
	for _, e := range []error{context.DeadlineExceeded, context.Canceled} {
		if !errors.Is(mcpHTTPError(errors.Join(e, errors.New(c.URL))), e) {
			t.Fatal("cancellation lost")
		}
	}
}
