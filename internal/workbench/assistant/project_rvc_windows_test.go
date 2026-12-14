package assistant

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"wechat-bot/internal/mediaspec"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/workbenchlink"
)

func TestProjectRVCChat(t *testing.T) {
	root := os.Getenv("AHS_RVC_PREVIEW_ROOT")
	if root == "" {
		t.Skip("use the extracted project and RVC previews with a synthetic backend")
	}
	if !workbenchlink.IsProjectTool(rvcbridge.Name) || (projectGrant{}).allows(rvcbridge.Name) {
		t.Fatal("defaults")
	}
	dir := filepath.Join(root, "模型 目录")
	const convert = `{"mode":"convert","voice_id":"demo","path":"输入.wav","output":"换声.wav","pitch":-2,"timeout_seconds":25}`
	const separate = `{"mode":"separate","model":"MGM_MAIN_v4.pth","path":"输入.wav","output":"分轨","params":["batch_size=2"],"device":"cpu"}`
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			ctx := t.Context()
			args, expected, mode, denied := convert, "换声.wav", "convert", separate
			if app == "douyin" {
				args, expected, mode, denied = separate, "分轨-vocals.wav", "separate", convert
			}
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				body := string(b)
				if !strings.Contains(body, rvcbridge.Name) || strings.Contains(body, "private-voice") || strings.Contains(body, "rvc.json") || strings.Contains(body, "added.index") || strings.Contains(body, "UklGR") {
					t.Error("unexpected schema or private data")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					enc, _ := json.Marshal(args)
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"test","type":"function","function":{"name":"project_workspace_rvc","arguments":`+string(enc)+`}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if !strings.Contains(body, "rvc_job_id") || !strings.Contains(body, expected) || !strings.Contains(body, "task_id") || !strings.Contains(body, "16000") {
					t.Error("missing receipt")
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"checked"},"finish_reason":"stop"}]}`)
			}))
			defer srv.Close()
			s := &reviewer{New(t.TempDir(), app), chatFixture{}, ctx}
			s.ProjectTools = filepath.Join(root, "publictools")
			cfg, e := s.configure(settings{Options: Options{Source: "independent", Provider: "compatible", Model: "fixture", Base: srv.URL + "/v1", Thinking: "off"}}, false)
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

			req.Action, req.Resources = "inspect-rvc", filepath.Join(dir, "rvc.json")
			value, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			review := value.(rvcbridge.Review)
			if len(review.Choices) != 3 {
				t.Fatal("fixture", review.Unavailable)
			}
			req.RVC = review.Approval
			for _, choice := range review.Choices {
				if choice.Mode == mode && choice.ID != "private-voice" {
					req.RVC.Selected = rvcbridge.Select([]rvcbridge.Choice{choice})
				}
			}
			req.Action, req.Directory, req.Ops = "grant", t.TempDir(), []string{"read"}
			if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
				t.Fatal("no create")
			}
			req.Ops = []string{"read", "create"}
			if req.RVC.Confirm(req.RVC.Tool, dir, true, true) == nil {
				t.Fatal("project overlap")
			}
			sample, e := os.ReadFile(filepath.Join(dir, "input.wav"))
			if e != nil || os.WriteFile(filepath.Join(req.Directory, "输入.wav"), sample, 0600) != nil {
				t.Fatal("input")
			}
			grant, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			q.Project = grant.(map[string]string)["project"]
			page, e = s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			q.Scope, q.Action, q.Text, q.ID = page.Scope, "send", "请处理项目中的输入.wav，按已批准的用途另存", "rvc"
			reply, e := s.chat(ctx, chatFixture{}, q)
			data, _ := json.Marshal(reply)
			if e != nil || calls.Load() != 2 || !strings.Contains(string(data), "换声与分离") {
				t.Fatal(e, calls.Load(), string(data))
			}
			verify := func(name string) {
				t.Helper()
				b, e := os.ReadFile(filepath.Join(req.Directory, name))
				rate, seconds, err := mediaspec.PCM16WAVInfo(b)
				if e != nil || err != nil || rate != 16000 || seconds != 0.1 {
					t.Fatal("saved WAV", e, err)
				}
			}
			verify(expected)
			var g projectGrant
			if e = s.record(projectRecord, &g, nil); e != nil {
				t.Fatal(e)
			}
			call := func(id, raw string) (string, error) {
				return s.projectCall(ctx, g, id, 1, rvcbridge.Name, []byte(raw), context.Context.Err)
			}
			if _, e = call("deny", denied); e == nil {
				t.Fatal("unauthorized mode")
			}
			if mode == "convert" {
				if _, e = call("deny", strings.Replace(convert, "demo", "private-voice", 1)); e == nil {
					t.Fatal("unauthorized voice")
				}
				return
			}
			verify("分轨-music.wav")
			if e = os.WriteFile(filepath.Join(req.Directory, "另存-vocals.wav"), []byte("keep"), 0600); e != nil {
				t.Fatal(e)
			}
			out, e := call("partial", strings.Replace(separate, "分轨", "另存", 1))
			if e != nil || !strings.Contains(out, `"remaining_tracks":["vocals.wav"]`) || !strings.Contains(out, `"state":"partial"`) {
				t.Fatal(e, out)
			}
			b, _ := os.ReadFile(filepath.Join(req.Directory, "另存-vocals.wav"))
			if string(b) != "keep" {
				t.Fatal("overwrote existing file")
			}
			verify("另存-music.wav")
			out, e = call("retry", strings.Replace(separate, `"分轨"`, `"补存","tracks":["vocals.wav"]`, 1))
			if e != nil || !strings.Contains(out, `"saved":1`) {
				t.Fatal(e, out)
			}
			verify("补存-vocals.wav")
			if _, e = os.Stat(filepath.Join(req.Directory, "补存-music.wav")); !os.IsNotExist(e) {
				t.Fatal("duplicate track")
			}
		})
	}
}
