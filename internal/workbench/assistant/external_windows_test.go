package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"wechat-bot/internal/componentactivity"
	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/externalbridge"
	"wechat-bot/internal/externalbridge/externaltest"
)

func setTestPause(t *testing.T, tools, id string, paused bool) {
	t.Helper()
	root, e := os.OpenRoot(tools)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if e = componentrefs.Edit(root, func(rows componentrefs.Entries) error {
		if paused {
			rows[id] = componentrefs.Entry{Disabled: true}
		} else {
			delete(rows, id)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
func TestExternalChat(t *testing.T) {
	root := os.Getenv("AHS_EXTERNAL_ROOT")
	if root == "" {
		t.Skip("needs external-tools portable package")
	}
	ctx := t.Context()
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			service := externaltest.Start(t)
			var calls atomic.Int32
			result, args, id := "echo-checked", `{"action":"call","id":"call:demo__echo","arguments":{"text":"你好"}}`, "call:demo__echo"
			if app == "douyin" {
				result, args, id = "mcp-checked", `{"action":"mcp-call","id":"mcp:rpc/second","arguments":{}}`, "mcp:rpc/second"
			}
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				for _, bad := range []string{externaltest.Token, "private-page", "private-remote-id", "登记.json", "mcp:rpc/first", "public_web"} {
					if strings.Contains(body, bad) {
						t.Error("private data or unselected tool")
					}
				}
				if !strings.Contains(body, externalbridge.Name) || !strings.Contains(body, id) {
					t.Error("missing selection")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"test","type":"function","function":{"name":"registered_external","arguments":%q}}]},"finish_reason":"tool_calls"}]}`, args)
					return
				}
				if !strings.Contains(body, result) {
					t.Error("missing tool output")
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"checked"},"finish_reason":"stop"}]}`)
			}))
			defer model.Close()
			s := New(t.TempDir(), app)
			s.ProjectTools = filepath.Join(t.TempDir(), "publictools")
			if e := os.CopyFS(s.ProjectTools, os.DirFS(filepath.Join(root, "publictools"))); e != nil {
				t.Fatal(e)
			}
			cfg, e := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Model: "fixture", Base: model.URL + "/v1", Thinking: "off"}}, false)
			if e != nil {
				t.Fatal(e)
			}
			lib := chatFixture{}
			q := chatRequest{Action: "history", Account: "101", Login: "r1", Revision: cfg.Revision}
			page, e := s.chat(ctx, lib, q)
			if e != nil {
				t.Fatal(e)
			}
			req := publicRequest{Action: "external-inspect", Account: q.Account, Login: q.Login, Revision: q.Revision, Scope: page.Scope, Config: service.File}
			inspect := func() {
				t.Helper()
				data, e := s.publicAction(ctx, lib, req)
				if e != nil {
					t.Fatal(req.Action, e)
				}
				req.Review = data.(map[string]any)["review"].(string)
			}
			inspect()
			if service.Pages.Load() != 0 {
				t.Fatal("implicit discovery")
			}
			req.Selected = []string{id}
			if app == "douyin" {
				req.Action, req.Server = "external-page", "rpc"
				inspect()
				inspect()
				if service.Pages.Load() != 2 {
					t.Fatal("missing catalog page")
				}
			} else {
				req.Selected = append(req.Selected, "start:demo__render")
			}
			req.Action = "external-grant"
			v, e := s.publicAction(ctx, lib, req)
			if e != nil {
				t.Fatal(e)
			}
			q.Public = v.(map[string]string)["public"]
			active, e := s.chat(ctx, lib, q)
			if e != nil || active.Scope == page.Scope {
				t.Fatal(e)
			}
			q.Action, q.Scope, q.ID, q.Text = "send", active.Scope, "first", "调用选定工具"
			if _, e = s.chat(ctx, lib, q); e != nil || calls.Load() != 2 {
				t.Fatal(e, calls.Load())
			}
			q.network = s.public.Load()
			call := func(n int, raw string) (string, error) {
				return s.publicCall(ctx, q, chatPin{}, cfg, n, externalbridge.Name, []byte(raw), func(c context.Context) error { return c.Err() })
			}
			if _, e = call(1, `{"action":"mcp-call","id":"mcp:rpc/first","arguments":{}}`); e == nil {
				t.Fatal("unselected tool")
			}
			if app == "bilibili" {
				start := `{"action":"start","id":"start:demo__render","arguments":{"text":"你好"}}`
				out, e := call(2, start)
				var job externalbridge.Job
				if e != nil || json.Unmarshal([]byte(out), &job) != nil || job.State != "waiting" || !job.CanCancel || strings.Contains(out, "private-remote-id") {
					t.Fatal("start", out, e)
				}
				if _, e = call(2, start); e == nil || service.Starts.Load() != 1 {
					t.Fatal("repeated submit")
				}
				program := q.network.external.Program.Directory
				if n, e := componentactivity.Pending(program); e != nil || n != 1 {
					t.Fatal("missing pending job", n, e)
				}
				setTestPause(t, s.ProjectTools, "external-tools", true)
				if _, e = call(9, start); e == nil || service.Starts.Load() != 1 {
					t.Fatal("submitted while paused")
				}
				if out, e = call(10, `{"action":"jobs"}`); e != nil || !strings.Contains(out, job.ID) {
					t.Fatal("missing jobs", out, e)
				}
				if n, e := componentactivity.Pending(program); e != nil || n != 1 {
					t.Fatal("unexpected activity after listing", n, e)
				}
				if out, e = call(3, `{"action":"cancel","task_id":"`+job.ID+`"}`); e != nil || !strings.Contains(out, "cancel_ack") {
					t.Fatal("cancel", out, e)
				}
				if out, e = call(4, `{"action":"poll","task_id":"`+job.ID+`"}`); e != nil || !strings.Contains(out, "job-checked") {
					t.Fatal("poll", out, e)
				}
				if n, e := componentactivity.Pending(program); e != nil || n != 0 {
					t.Fatal("completed job left pending", n, e)
				}
				setTestPause(t, s.ProjectTools, "external-tools", false)
			}
			if e = os.WriteFile(service.File, []byte("{}"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = s.chat(ctx, lib, q); e == nil {
				t.Fatal("reused changed registration")
			}
		})
	}
}
