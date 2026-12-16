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
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbenchlink"
)

func TestProjectRegisteredVoiceChat(t *testing.T) {
	root := os.Getenv("AHS_VOICE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("use project and station-speech preview with synthetic registration")
	}
	if !workbenchlink.IsProjectTool(voicebridge.Name) || (projectGrant{}).allows(voicebridge.Name) {
		t.Fatal("grant defaults")
	}
	for _, app := range []string{"bilibili", "douyin"} {
		t.Run(app, func(t *testing.T) {
			ctx := t.Context()
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				body := string(b)
				if !strings.Contains(body, voicebridge.Name) || !strings.Contains(body, "demo") || strings.Contains(body, "private-voice") || strings.Contains(body, "mine.json") || strings.Contains(body, "runner.py") || strings.Contains(body, "UklGR") {
					t.Error("voice schema or privacy")
				}
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"test","type":"function","function":{"name":"project_workspace_voice","arguments":"{\"text\":\"合成样例\",\"voice_id\":\"demo\",\"speed\":1.25,\"output\":\"样例.wav\"}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				if !strings.Contains(body, "speech_job_id") || !strings.Contains(body, "task_id") || !strings.Contains(body, "16000") {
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

			req.Action, req.Resources = "inspect-voice", filepath.Join(root, "合成测试", "mine.json")
			value, e := s.projectAction(ctx, chatFixture{}, req)
			if e != nil {
				t.Fatal(e)
			}
			review := value.(voicebridge.Review)
			if len(review.Voices) != 2 {
				t.Fatal("expected two fixture voices")
			}
			req.Voice = review.Approval
			req.Voice.IDs = "demo"
			req.Action, req.Directory, req.Ops = "grant", t.TempDir(), []string{"read"}
			if _, e = s.projectAction(ctx, chatFixture{}, req); e == nil {
				t.Fatal("allowed without create")
			}
			req.Ops = []string{"create"}
			if req.Voice.Confirm(req.Voice.Tool, filepath.Dir(req.Resources), true) == nil {
				t.Fatal("resource overlap")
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
			q.Scope, q.Action, q.Text, q.ID = page.Scope, "send", "请用登记声线 demo 合成样例并另存为样例.wav", "voice"
			reply, e := s.chat(ctx, chatFixture{}, q)
			data, _ := json.Marshal(reply)
			if e != nil || calls.Load() != 2 || !strings.Contains(string(data), "登记声线合成") {
				t.Fatal(e, calls.Load(), string(data))
			}
			b, e := os.ReadFile(filepath.Join(req.Directory, "样例.wav"))
			rate, seconds, err := mediaspec.PCM16WAVInfo(b)
			if e != nil || err != nil || rate != 16000 || seconds != 0.1 {
				t.Fatal("saved WAV", e, err)
			}
			var g projectGrant
			if e = s.record(projectRecord, &g, nil); e != nil {
				t.Fatal(e)
			}
			for _, args := range []string{`{"voice_id":"private-voice","text":"样例","speed":1.25,"output":"不可用.wav"}`, `{"voice_id":"demo","speed":3,"text":"样例","output":"过快.wav"}`, `{"voice_id":"demo","text":"样例","output":"../越界.wav"}`} {
				if _, e = s.projectCall(ctx, g, "deny", 1, voicebridge.Name, []byte(args), context.Context.Err); e == nil {
					t.Fatal("accepted", args)
				}
			}
		})
	}
}
