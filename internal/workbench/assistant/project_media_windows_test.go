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

	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/mediabridge/mediatest"
	"wechat-bot/internal/workbenchlink"
)

func TestCreatorProjectMedia(t *testing.T) {
	if !workbenchlink.IsProjectTool(mediabridge.Name) || (projectGrant{}).allows(mediabridge.Name) {
		t.Fatal("tool classification or default")
	}
	root := os.Getenv("AHS_MEDIA_PREVIEW_ROOT")
	if root == "" {
		t.Skip("requires extracted project-development and media-understanding tools")
	}
	ctx := t.Context()
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			f := mediatest.Start(t)
			args, expected := mediatest.Images, "图片样例"
			if app == "douyin" {
				args, expected = mediatest.Audio, "听辨样例"
			}
			var calls atomic.Int32
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				if !strings.Contains(body, mediabridge.Name) || strings.Contains(body, f.Key) || strings.Contains(body, "模型服务.json") || strings.Contains(body, "base64,") {
					t.Error("model tool or privacy")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					quoted, _ := json.Marshal(args)
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"sample","type":"function","function":{"name":"project_workspace_media","arguments":`+string(quoted)+`}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if !strings.Contains(body, expected) || !strings.Contains(body, "coverage") || !strings.Contains(body, "resource_version") {
					t.Error("missing verified result")
				}
				if app == "bilibili" && (!strings.Contains(body, "partial") || !strings.Contains(body, "total_tokens") || !strings.Contains(body, "1200")) {
					t.Error("lost truncation or usage")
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
			req.Action, req.Resources = "inspect-media", f.Config
			response, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			review := response.(mediabridge.Review)
			data, _ := json.Marshal(review)
			if len(review.Services) != 3 || strings.Contains(string(data), f.Key) {
				t.Fatal("review")
			}
			req.Media = review.Approval
			req.Media.Image = app == "bilibili"
			req.Media.Audio = app == "douyin"
			req.Media.Transcribe = app == "douyin"
			req.Action, req.Directory, req.Ops = "grant", f.Project, []string{"list"}
			if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
				t.Fatal("without read")
			}
			req.Ops = []string{"read"}
			grant, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			q.Project = grant.(map[string]string)["project"]
			page, e = s.chat(ctx, chatFixture{}, q)
			if e != nil {
				t.Fatal(e)
			}
			q.Scope, q.Action, q.Text, q.ID = page.Scope, "send", "请按授权分析素材", "sample"
			if _, e = s.chat(ctx, chatFixture{}, q); e != nil || calls.Load() != 2 {
				t.Fatal(e, calls.Load())
			}
			g, _, e := s.projectSession(ctx, page.owner, q.Project)
			if e != nil {
				t.Fatal(e)
			}
			call := func(raw string) (string, error) {
				return s.projectCall(ctx, g, "extra", 1, mediabridge.Name, []byte(raw), context.Context.Err)
			}
			if app == "bilibili" {
				for _, invalid := range []string{mediatest.Audio, `{"mode":"image","files":[{"path":"../outside.png"}]}`, `{"mode":"image","files":[{"path":"封面.png"}],"endpoint":"http://127.0.0.1"}`, `{"mode":"image","files":[{"path":"封面.png","resource_version":"wrong"}]}`} {
					if _, e = call(invalid); e == nil {
						t.Fatal("unexpected exposure")
					}
				}
				if f.Images.Load() != 1 || f.Audio.Load() != 0 {
					t.Fatal("unauthorized send")
				}
			} else {
				if out, e := call(mediatest.Transcribe); e != nil || !strings.Contains(out, "转写样例") || f.Transcripts.Load() != 1 {
					t.Fatal(out, e)
				}
			}
			if e = os.WriteFile(f.Config, []byte("{}"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = call(args); e == nil {
				t.Fatal("changed service")
			}
		})
	}
}
