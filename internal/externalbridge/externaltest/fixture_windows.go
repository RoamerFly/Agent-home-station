// Package externaltest provides a loopback service with synthetic credentials.
package externaltest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

type Service struct {
	File                 string
	Calls, Starts, Pages atomic.Int32
}

const Token = "synthetic-value-for-bridge"

func Start(t *testing.T) *Service {
	t.Helper()
	s := &Service{File: filepath.Join(t.TempDir(), "登记.json")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+Token {
			t.Error("missing private header")
			http.Error(w, "denied", 403)
			return
		}
		switch r.URL.Path {
		case "/echo":
			s.Calls.Add(1)
			var v struct{ Text string }
			if json.NewDecoder(r.Body).Decode(&v) != nil || v.Text != "你好" {
				t.Error("lost input")
			}
			io.WriteString(w, `{"text":"echo-checked"}`)
		case "/jobs":
			s.Starts.Add(1)
			io.WriteString(w, `{"task":{"id":"private-remote-id"},"state":"waiting"}`)
		case "/jobs/private-remote-id":
			io.WriteString(w, `{"state":"done","text":"job-checked"}`)
		case "/jobs/private-remote-id/cancel":
			io.WriteString(w, `{"ok":true}`)
		case "/mcp":
			var q struct {
				ID     json.RawMessage
				Method string
				Params struct{ Cursor, Name string }
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil {
				t.Error("invalid rpc")
				return
			}
			var data string
			switch q.Method {
			case "initialize":
				data = `{"protocolVersion":"2025-03-26","capabilities":{"tools":{}},"serverInfo":{"name":"test","version":"1"}}`
			case "notifications/initialized":
				w.WriteHeader(202)
				return
			case "tools/list":
				s.Pages.Add(1)
				if q.Params.Cursor == "" {
					data = `{"tools":[{"name":"first","inputSchema":{"type":"object"}}],"nextCursor":"private-page"}`
				} else if q.Params.Cursor == "private-page" {
					data = `{"tools":[{"name":"second","inputSchema":{"type":"object"}}]}`
				} else {
					t.Error("unexpected cursor")
					return
				}
			case "tools/call":
				if q.Params.Name != "second" {
					t.Error("unexpected mcp tool")
				}
				data = `{"content":[{"type":"text","text":"mcp-checked"}]}`
			default:
				t.Error(q.Method)
				return
			}
			fmt.Fprintf(w, `{"id":%s,"jsonrpc":"2.0","result":%s}`, q.ID, data)
		default:
			t.Error("unexpected request")
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	b := fmt.Sprintf(`{"connections":[{"enabled":true,"secrets":{"KEY":"%[1]s"},"manifest":{"id":"demo","name":"fixture","tools":[
 {"name":"echo","description":"echo text","input_schema":{"type":"object"},"url":"%[2]s/echo","method":"POST","headers":{"Authorization":"Bearer {{secret.KEY}}"},"body_template":{"text":"{{arg.text}}"},"text_path":"text"},
 {"name":"render","description":"job","input_schema":{"type":"object"},"url":"%[2]s/jobs","method":"POST","headers":{"Authorization":"Bearer {{secret.KEY}}"},"body_template":{"text":"{{arg.text}}"},"text_path":"text","job":{"id_path":"task.id","cancel":{"url":"%[2]s/jobs/{{result.task.id}}/cancel","headers":{"Authorization":"Bearer {{secret.KEY}}"}}},"poll":{"url":"%[2]s/jobs/{{result.task.id}}","headers":{"Authorization":"Bearer {{secret.KEY}}"},"status_path":"state","done_values":["done"],"failed_values":["failed"],"text_path":"text"}}
 ]}}],"mcp_servers":[{"id":"rpc","transport":"http","url":"%[2]s/mcp","enabled":true,"headers":{"Authorization":"Bearer %[1]s"}}]}`, Token, srv.URL)
	if e := os.WriteFile(s.File, []byte(b), 0600); e != nil {
		t.Fatal(e)
	}
	return s
}
