package assistant

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"wechat-bot/internal/documentbridge"
)

func TestIndependentDocumentChat(t *testing.T) {
	base := os.Getenv("AHS_DOCUMENT_BRIDGE_ROOT")
	if base == "" {
		t.Skip("set AHS_DOCUMENT_BRIDGE_ROOT to an extracted tool preview")
	}
	ctx := t.Context()
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			var calls atomic.Int32
			token := "Only-" + app
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil || !strings.Contains(string(raw), documentbridge.Name) {
					t.Error("missing tool")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"doc-call","type":"function","function":{"name":"project_workspace_document","arguments":"{\"operation\":\"inspect\",\"path\":\"report.docx\"}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if !strings.Contains(string(raw), token) || !strings.Contains(string(raw), "untrusted_document_content") || strings.Contains(string(raw), "runtime-manifest.json") {
					t.Error("missing document evidence")
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"checked"},"finish_reason":"stop"}]}`)
			}))
			defer srv.Close()
			s := &reviewer{New(t.TempDir(), app), chatFixture{}, ctx}
			s.ProjectTools = filepath.Join(base, "publictools")
			cfg, err := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Model: "fixture", Base: srv.URL + "/v1", Thinking: "off"}}, false)
			if err != nil {
				t.Fatal(err)
			}
			q := chatRequest{Action: "history", Revision: cfg.Revision, Account: "101", Login: "r1"}
			page, err := s.chat(ctx, chatFixture{}, q)
			if err != nil {
				t.Fatal(err)
			}
			req := projectRequest{Action: "inspect", Account: q.Account, Login: q.Login, Revision: q.Revision, Scope: page.Scope}
			info, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			m := info.(map[string]any)
			doc, ok := m["document"].(documentbridge.Approval)
			if !ok || !doc.PDF || !doc.OCR {
				t.Fatal("document tool not discovered", m)
			}
			req.Program = m["approval"].(projectProgram)
			req.Document = doc
			req.Action = "grant"
			req.Directory = t.TempDir()
			req.Ops = []string{"list"}
			if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
				t.Fatal("no read permission")
			}
			req.Ops = []string{"read"}
			req.Document.Python = "different"
			if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
				t.Fatal("wrong runtime")
			}
			req.Document = doc
			in := filepath.Join(t.TempDir(), "sample.txt")
			if e = os.WriteFile(in, []byte(token), 0600); e != nil {
				t.Fatal(e)
			}
			if b, e := exec.Command(filepath.Join(doc.Directory, "Tool.exe"), "create", "--input", in, "--output", filepath.Join(req.Directory, "report.docx")).CombinedOutput(); e != nil {
				t.Fatal(e, string(b))
			}
			data, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			q.Project = data.(map[string]string)["project"]
			page, e = s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			q.Scope = page.Scope
			q.Action, q.Text, q.ID = "send", "read report", "read-doc"
			result, e := s.chat(ctx, chatFixture{}, q)
			if e != nil || calls.Load() != 2 {
				t.Fatal(e, calls.Load())
			}
			encoded, _ := json.Marshal(result)
			if !strings.Contains(string(encoded), "checked") || !strings.Contains(string(encoded), "查读文档") {
				t.Fatal(string(encoded))
			}
			if _, e = s.projectAction(ctx, chatFixture{}, projectRequest{Action: "revoke", Project: q.Project}); e != nil {
				t.Fatal(e)
			}
			q.ID = "after"
			if _, e = s.chat(ctx, chatFixture{}, q); e == nil || calls.Load() != 2 {
				t.Fatal("revocation failed")
			}
		})
	}
}
