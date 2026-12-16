package admin

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"encoding/json"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbench/projectbridge"
)

func TestDesktopProjectVoice(t *testing.T) { testDesktopProjectAudioModel(t, false) }
func TestDesktopProjectRVC(t *testing.T)   { testDesktopProjectAudioModel(t, true) }
func testDesktopProjectAudioModel(t *testing.T, rvc bool) {
	key := "AHS_VOICE_PREVIEW_ROOT"
	if rvc {
		key = "AHS_RVC_PREVIEW_ROOT"
	}
	root := os.Getenv(key)
	if root == "" {
		t.Skip("set " + key + " to use synthetic audio fixtures")
	}
	for _, source := range []string{"independent", "station"} {
		t.Run(source, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			dir := t.TempDir()
			native := &desktopProjectNative{login: "synthetic-login"}
			cfg := defaults()
			cfg.PrivateEnabled = true
			cfg.Companion.Enabled = true
			cfg.AI = &DesktopAI{Source: source}
			cfg.DirectIDs = []string{"owner"}
			a := agentDefaults()
			a.Host.Mode = "files"
			if source == "station" {
				cfg.AI.Grant = "test-grant"
			}
			a.PrivilegedThreads = []string{"owner"}
			a.OwnerIDs = []string{"owner"}
			m := &Manager{native: native, dir: dir, bridge: projectTestBridge{windowsBridge{dir}}, config: cfg, agent: &agentControl{settings: a}, execution: &wechatExecution{ctx: ctx, cancel: cancel, client: native, scope: native.login}}
			p := m.bridge.projects(m).(*desktopProjects)
			m.projects = p
			p.tools = filepath.Join(root, "publictools")
			result, e := p.action(ctx, desktopApproval{Action: "status"})
			if e != nil {
				t.Fatal(e)
			}
			view := result.(map[string]any)

			q := desktopApproval{Action: "inspect-voice", Thread: "owner", Program: view["approval"].(projectbridge.Program), Pin: view["pin"].(string), Resources: filepath.Join(root, "合成测试", "mine.json"), Directory: t.TempDir()}
			name, job, output := privateVoiceTool, "speech_job_id", "问候.wav"
			args := `{"voice_id":"demo","text":"你好","speed":1.25,"output":"问候.wav"}`
			if rvc {
				q.Action = "inspect-rvc"
				q.Resources = filepath.Join(root, "模型 目录", "rvc.json")
				name, job, output = privateRVCTool, "rvc_job_id", "换声.wav"
				args = `{"mode":"convert","voice_id":"demo","path":"输入.wav","output":"换声.wav","pitch":-2}`
				if source == "station" {
					output = "分轨-vocals.wav"
					args = `{"mode":"separate","model":"MGM_MAIN_v4.pth","path":"输入.wav","output":"分轨","device":"cpu","params":["batch_size=2"]}`
				}
			}
			result, e = p.action(ctx, q)
			if e != nil {
				t.Fatal(e)
			}
			if rvc {
				review := result.(rvcbridge.Review)
				q.RVC = review.Approval
				for _, v := range review.Choices {
					if source == "independent" && v.ID == "demo" || source == "station" && v.Mode == "separate" {
						q.RVC.Selected = rvcbridge.Select([]rvcbridge.Choice{v})
					}
				}
				data, e := os.ReadFile(filepath.Join(root, "模型 目录", "input.wav"))
				if e != nil || os.WriteFile(filepath.Join(q.Directory, "输入.wav"), data, 0600) != nil {
					t.Fatal("input")
				}
			} else {
				q.Voice = result.(voicebridge.Review).Approval
				q.Voice.IDs = "demo"
			}
			q.Action = "grant"
			q.Ops = []string{"read"}
			if _, e = p.action(ctx, q); e == nil {
				t.Fatal("missing create")
			}
			q.Ops = []string{"create"}
			if rvc {
				if _, e = p.action(ctx, q); e == nil {
					t.Fatal("no read")
				}
				q.Ops = append(q.Ops, "read")
			}
			if _, e = p.action(ctx, q); e != nil {
				t.Fatal(e)
			}

			m.config.Enabled = true
			in := companion.Input{Channel: "wechat", Account: "test", Thread: "owner", Sender: "owner", TraceID: "trace", MessageTime: time.Now().Add(time.Second).Format(time.RFC3339Nano)}
			for i := range 4 {
				bad := in
				switch i {
				case 0:
					bad.PrivateQuote = "private"
				case 1:
					bad.IsGroup = true
				case 2:
					bad.MessageTime = time.Unix(1, 0).Format(time.RFC3339Nano)
				case 3:
					bad.Thread = "other"
					bad.Sender = "other"
				}
				s := p.session()
				s.SetTrace(bad)
				if _, e = s.Call(ctx, name, []byte(args)); e == nil {
					t.Fatal("unexpected access", i)
				}
			}
			local := &permittedTools{manager: m}
			local.SetTrace(in)
			var s desktopProjectAccess = local.project
			var caller companion.ToolAccess = local
			if source == "station" {
				linked := m.stationConversationTools(nil, *m.config.AI)
				linked.SetTrace(in)
				s, caller = linked, linked
			}
			tools, e := s.List(ctx)
			want := []string{projectPrefix + "status", projectPrefix + "write", projectPrefix + "upload_step", projectPrefix + "staged_tasks", name}
			if rvc {
				want = append(want, projectPrefix+"read")
			}
			got := make([]string, 0, len(tools))
			for _, tool := range tools {
				got = append(got, tool.Name)
			}
			slices.Sort(want)
			slices.Sort(got)
			if e != nil || !slices.Equal(got, want) || !desktopEphemeral(name) {
				t.Fatal(e, got, want)
			}

			schema, _ := json.Marshal(tools)
			if strings.Contains(string(schema), "private-voice") || strings.Contains(string(schema), filepath.Base(q.Resources)) {
				t.Fatal("exposed registration")
			}
			denied := strings.Replace(args, "demo", "private-voice", 1)
			if denied == args {
				denied = strings.Replace(args, "MGM_MAIN_v4.pth", "missing.pth", 1)
			}
			if _, e = caller.Call(ctx, name, []byte(denied)); e == nil {
				t.Fatal("unapproved voice")
			}
			out, e := caller.Call(ctx, name, []byte(args))
			if e != nil || !strings.Contains(out, job) || !strings.Contains(out, "task_id") {
				t.Fatal("missing receipt", e)
			}
			if st, e := os.Stat(filepath.Join(q.Directory, output)); e != nil || st.Size() <= 44 {
				t.Fatal("missing product", e)
			}
			if rvc && source == "station" && strings.Count(out, "task_id") != 2 {
				t.Fatal("missing second track")
			}
			m.config.AI.Source = map[string]string{"station": "independent", "independent": "station"}[source]
			if s.ValidateGenerationSources(ctx) == nil {
				t.Fatal("source switch retained grant")
			}
		})
	}
}
