package assistant

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/workbenchlink"
)

func TestProjectTranscriptChat(t *testing.T) {
	if !workbenchlink.IsProjectTool(asrbridge.Name) || (projectGrant{}).allows(asrbridge.Name) {
		t.Fatal("unexpected project defaults")
	}
	root, resources := os.Getenv("AHS_ASR_PREVIEW_ROOT"), os.Getenv("AHS_ASR_RESOURCES")
	if root == "" || resources == "" {
		t.Skip("use the audio.cpp and project preview with a local engine and synthetic sample.wav")
	}
	sample, err := os.ReadFile(filepath.Join(root, "sample.wav"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				if !strings.Contains(body, asrbridge.Name) || strings.Contains(body, "UklGR") || strings.Contains(body, "audiocpp_cli") || strings.Contains(body, ".gguf") {
					t.Error("missing tool or leaked local data")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"test","type":"function","function":{"name":"project_workspace_transcribe","arguments":"{\"path\":\"sample.wav\",\"language\":\"zh\",\"threads\":4}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if !strings.Contains(body, "untrusted_local_transcript") || !strings.Contains(body, "星期一") {
					t.Error("missing synthetic transcript")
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
			req.Action, req.Resources = "inspect-asr", resources
			result, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			req.ASR = result.(asrbridge.Approval)
			req.Action, req.Directory, req.Ops = "grant", t.TempDir(), []string{"list"}
			if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
				t.Fatal("missing read permission")
			}
			req.Ops = []string{"read"}
			if e = os.WriteFile(filepath.Join(req.Directory, "sample.wav"), sample, 0600); e != nil {
				t.Fatal(e)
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
			q.Scope, q.Action, q.Text, q.ID = page.Scope, "send", "转写 sample.wav", "read-speech"
			reply, e := s.chat(ctx, chatFixture{}, q)
			data, _ := json.Marshal(reply)
			if e != nil || calls.Load() != 2 || !strings.Contains(string(data), "本机语音转写") {
				t.Fatal(e, calls.Load(), string(data))
			}
		})
	}
}
