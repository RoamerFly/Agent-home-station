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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/comfybridge/comfytest"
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
	checkCreatorTasks(t, root, false)
}
func TestYuECreatorChat(t *testing.T) {
	root := os.Getenv("AHS_YUE_ROOT")
	if root == "" {
		t.Skip("run via test_yue_standalone.py with YuE and project-development")
	}
	checkCreatorTasks(t, root, true)
}
func checkCreatorTasks(t *testing.T, root string, music bool) {
	ctx := t.Context()
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			var server *comfytest.Server
			mode, target, args := "sample", "result.png", `{"action":"run","workflow":"sample","inputs":{"width":96}}`
			if music {
				port, e := strconv.ParseUint(os.Getenv("AHS_YUE_PORT"), 10, 16)
				if e != nil {
					t.Fatal(e)
				}
				server = &comfytest.Server{Port: uint16(port)}
				mode, target = "original", "成品.flac"
				ref := ""
				if app == "douyin" {
					mode = "cover"
					ref = `,"reference":"参考.wav"`
				}
				args = fmt.Sprintf(`{"action":"run","workflow":%q,"inputs":{"style":"folk","lyrics":"hello","duration_seconds":1,"seed":7}%s}`, mode, ref)
			} else {
				server = comfytest.Start(t)
			}
			var calls atomic.Int32
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(raw), "local_comfy") || strings.Contains(string(raw), "ticket.json") || strings.Contains(string(raw), "registry.json") {
					t.Error("tool exposure")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"test","type":"function","function":{"name":"local_comfy","arguments":%q}}]},"finish_reason":"tool_calls"}]}`, args)
					return
				}
				if !strings.Contains(string(raw), "submitted") {
					t.Error("no submit receipt", string(raw[len(raw)-min(len(raw), 400):]))
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"checked"},"finish_reason":"stop"}]}`)
			}))
			defer model.Close()
			s := &reviewer{New(t.TempDir(), app), chatFixture{}, ctx}
			s.ProjectTools = filepath.Join(t.TempDir(), "publictools")
			if e := os.CopyFS(s.ProjectTools, os.DirFS(filepath.Join(root, "publictools"))); e != nil {
				t.Fatal(e)
			}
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
			if mode == "cover" {
				req.Ops = append(req.Ops, "read")
				b, e := os.ReadFile(os.Getenv("AHS_YUE_WAV"))
				if e != nil || os.WriteFile(filepath.Join(req.Directory, "参考.wav"), b, 0600) != nil {
					t.Fatal("fixture WAV")
				}
			}
			project, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			q.Project = project.(map[string]string)["project"]
			page, e = s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			cr := comfyRequest{Music: music, Action: "inspect", Account: q.Account, Login: q.Login, Revision: q.Revision, Scope: page.Scope, Project: q.Project, Directory: server.Directory, Port: server.Port}
			result, e := s.comfyAction(ctx, chatFixture{}, cr)
			if e != nil {
				t.Fatal(e)
			}
			cr.Action, cr.Selected = "grant", []string{mode}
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
			q.Scope, q.Action, q.Text, q.ID = page.Scope, "send", "提交 "+mode, "once"
			if music {
				plan := q
				plan.local = s.comfy.Load()
				plan.grant, _, e = s.projectSession(ctx, page.owner, q.Project)
				if e != nil {
					t.Fatal(e)
				}
				out, e := s.comfyCall(ctx, plan, chatPin{}, cfg, 0, []byte(strings.Replace(args, "run", "plan", 1)), ctxCheckComfy)
				if e != nil || !strings.Contains(out, "planned") {
					t.Fatal("plan", out, e)
				}
			}
			if _, e = s.chat(ctx, chatFixture{}, q); e != nil {
				t.Fatal(e)
			}
			cr.Action, cr.Scope, cr.Comfy = "jobs", q.Scope, q.Comfy
			result, e = s.comfyAction(ctx, chatFixture{}, cr)
			if e != nil {
				t.Fatal(e)
			}
			jobs := result.([]comfybridge.Job)
			if len(jobs) != 1 || !music && server.Posts.Load() != 1 {
				t.Fatal(jobs)
			}
			q.local = s.comfy.Load()
			q.grant, _, e = s.projectSession(ctx, page.owner, q.Project)
			if e != nil {
				t.Fatal(e)
			}
			toolID := "comfyui"
			if music {
				toolID = "yue"
			}
			setTestPause(t, s.ProjectTools, toolID, true)
			if _, e = s.comfyCall(ctx, q, chatPin{}, cfg, 91, []byte(args), ctxCheckComfy); e == nil {
				t.Fatal("run while disabled")
			}
			for i, action := range []string{"status", "cancel", "export"} {
				if action == "export" {
					setTestPause(t, s.ProjectTools, toolID, false)
				}
				args, _ := json.Marshal(map[string]string{"action": action, "task_id": jobs[0].ID, "path": target})
				out, e := s.comfyCall(ctx, q, chatPin{}, cfg, i+1, args, ctxCheckComfy)
				if e != nil || action == "status" && !strings.Contains(out, "completed") || action == "cancel" && !strings.Contains(out, fmt.Sprintf(`"cancel_dispatched":%t`, music)) {
					t.Fatal(action, out, e)
				}
			}
			if _, e = os.Stat(filepath.Join(req.Directory, target)); e != nil || !music && server.Cancels.Load() != 1 {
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
