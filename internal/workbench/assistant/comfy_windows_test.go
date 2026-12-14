package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"wechat-bot/internal/comfybridge"
)

func TestComfyPrivateLedger(t *testing.T) {
	s := New(t.TempDir(), "douyin")
	a := chatScope("douyin", "a", "login", "independent", "1", chatPin{}, false)
	add := s.comfyLedger(a)
	r := comfybridge.Record{Job: comfybridge.Job{ID: "unique"}, Ticket: json.RawMessage(`{"key":"example"}`)}
	if _, e := add(&r, true); e != nil {
		t.Fatal(e)
	}
	if _, e := add(&r, true); e == nil {
		t.Fatal("duplicate dispatch")
	}
	for _, owner := range []string{chatScope("douyin", "b", "login", "independent", "1", chatPin{}, false), chatScope("douyin", "a", "login", "station", "1", chatPin{}, false)} {
		rows, e := s.comfyLedger(owner)(nil, false)
		if e != nil || len(rows) != 0 {
			t.Fatal("crossed owner", e)
		}
	}
	rows, e := New(s.base, s.app).comfyLedger(a)(nil, false)
	if e != nil || len(rows) != 1 || string(rows[0].Ticket) != string(r.Ticket) {
		t.Fatal("missing after restart", e)
	}
}

func TestComfyCreatorChat(t *testing.T) {
	root := os.Getenv("AHS_COMFY_PREVIEW_ROOT")
	if root == "" {
		t.Skip("requires the local ComfyUI and project-development CLI previews")
	}
	ctx := t.Context()
	dir := t.TempDir()
	graph := []byte(`{"1":{"class_type":"EmptyImage","inputs":{"width":64,"height":64,"batch_size":1,"color":0}},"9":{"class_type":"SaveImage","inputs":{"images":["1",0],"filename_prefix":"test"}}}`)
	reg := fmt.Sprintf(`{"schema_version":1,"comfyui_version":"0.37.2","workflows":[{"id":"sample","label":"Sample","graph":"sample.json","save_node":"9","sha256":"%x","parameters":[{"id":"width","label":"Width","kind":"integer","minimum":16,"maximum":256,"node":"1","input":"width","required":true}]}]}`, sha256.Sum256(graph))
	for name, b := range map[string][]byte{"sample.json": graph, "registry.json": []byte(reg)} {
		if e := os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			var prompt atomic.Value
			var posts, cancels, calls atomic.Int32
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				id, _ := prompt.Load().(string)
				switch r.Method + " " + r.URL.Path {
				case "GET /system_stats":
					fmt.Fprint(w, `{"system":{"comfyui_version":"0.37.2"}}`)
				case "POST /prompt":
					var p struct {
						ID string `json:"prompt_id"`
					}
					if json.NewDecoder(r.Body).Decode(&p) != nil || p.ID == "" {
						t.Error("missing prompt id")
					}
					posts.Add(1)
					prompt.Store(p.ID)
					fmt.Fprintf(w, `{"prompt_id":%q}`, p.ID)
				case "GET /api/jobs/" + id:
					fmt.Fprintf(w, `{"id":%q,"status":"in_progress"}`, id)
				case "GET /history/" + id:
					fmt.Fprintf(w, `{%q:{"status":{"status_str":"success","completed":true},"outputs":{"9":{"images":[{"filename":"image_00001_.png","subfolder":%q,"type":"output"}]}}}}`, id, "station-"+id)
				case "POST /api/jobs/" + id + "/cancel":
					cancels.Add(1)
					fmt.Fprint(w, `{"cancelled":false}`)
				case "GET /view":
					w.Header().Set("Content-Type", "image/png")
					_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 96, 64)))
				default:
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(raw), "local_comfy") || strings.Contains(string(raw), "ticket.json") || strings.Contains(string(raw), "registry.json") {
					t.Error("tool exposure")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"test","type":"function","function":{"name":"local_comfy","arguments":"{\"action\":\"run\",\"workflow\":\"sample\",\"inputs\":{\"width\":96}}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if !strings.Contains(string(raw), "submitted") {
					t.Error("no submit receipt", string(raw[len(raw)-min(len(raw), 400):]))
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"checked"},"finish_reason":"stop"}]}`)
			}))
			defer model.Close()
			s := &reviewer{New(t.TempDir(), app), chatFixture{}, ctx}
			s.ProjectTools = filepath.Join(root, "publictools")
			cfg, e := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Model: "fixture", Base: model.URL + "/v1", Thinking: "off"}}, false)
			if e != nil {
				t.Fatal(e)
			}
			q := chatRequest{Action: "history", Revision: cfg.Revision, Account: "101", Login: "r1"}
			page, e := s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			req := projectRequest{Action: "inspect", Account: q.Account, Login: q.Login, Revision: q.Revision, Scope: page.Scope}
			info, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			req.Program = info.(map[string]any)["approval"].(projectProgram)
			req.Action, req.Directory, req.Ops = "grant", t.TempDir(), []string{"create"}
			project, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			q.Project = project.(map[string]string)["project"]
			page, e = s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			cr := comfyRequest{Action: "inspect", Account: q.Account, Login: q.Login, Revision: q.Revision, Scope: page.Scope, Project: q.Project, Directory: dir, Port: uint16(backend.Listener.Addr().(*net.TCPAddr).Port)}
			result, e := s.comfyAction(ctx, chatFixture{}, cr)
			if e != nil {
				t.Fatal(e)
			}
			cr.Action, cr.Selected = "grant", []string{"sample"}
			if _, e = s.comfyAction(ctx, chatFixture{}, cr); e == nil {
				t.Fatal("unconfirmed workflow")
			}
			cr.Stamp = result.(map[string]any)["stamp"].(string)
			token, e := s.comfyAction(ctx, chatFixture{}, cr)
			if e != nil {
				t.Fatal(e)
			}
			q.Comfy = token.(map[string]string)["comfy"]
			page, e = s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			q.Scope, q.Action, q.Text, q.ID = page.Scope, "send", "提交样图", "once"
			if _, e = s.chat(ctx, chatFixture{}, q); e != nil {
				t.Fatal(e)
			}
			cr.Action, cr.Scope, cr.Comfy = "jobs", q.Scope, q.Comfy
			result, e = s.comfyAction(ctx, chatFixture{}, cr)
			if e != nil {
				t.Fatal(e)
			}
			jobs := result.([]comfybridge.Job)
			if len(jobs) != 1 || posts.Load() != 1 {
				t.Fatal(jobs)
			}
			q.local = s.comfy.Load()
			q.grant, _, e = s.projectSession(ctx, page.owner, q.Project)
			if e != nil {
				t.Fatal(e)
			}
			for i, action := range []string{"status", "cancel", "export"} {
				args, _ := json.Marshal(map[string]string{"action": action, "task_id": jobs[0].ID, "path": "result.png"})
				out, e := s.comfyCall(ctx, q, chatPin{}, cfg, i+1, args, ctxCheckComfy)
				if e != nil || action == "status" && !strings.Contains(out, "completed") || action == "cancel" && !strings.Contains(out, `"cancel_dispatched":false`) {
					t.Fatal(action, out, e)
				}
			}
			if _, e = os.Stat(filepath.Join(req.Directory, "result.png")); e != nil || cancels.Load() != 1 {
				t.Fatal(e)
			}
			cr.Action = "revoke"
			if _, e = s.comfyAction(ctx, chatFixture{}, cr); e != nil {
				t.Fatal(e)
			}
			q.Action = "history"
			if _, e = s.chat(ctx, chatFixture{}, q); e == nil {
				t.Fatal("reused revoked session")
			}
		})
	}
}
func ctxCheckComfy(c context.Context) error { return c.Err() }
