package admin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"encoding/json"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbench/projectbridge"
)

func TestDesktopProjectVoice(t *testing.T) {
	root := os.Getenv("AHS_VOICE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_VOICE_PREVIEW_ROOT to the synthetic voice preview")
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
			result, e = p.action(ctx, q)
			if e != nil {
				t.Fatal(e)
			}
			q.Voice = result.(voicebridge.Review).Approval
			q.Voice.IDs = "demo"
			q.Action = "grant"
			q.Ops = []string{"read"}
			if _, e = p.action(ctx, q); e == nil {
				t.Fatal("missing create")
			}
			q.Ops = []string{"create"}
			if _, e = p.action(ctx, q); e != nil {
				t.Fatal(e)
			}
			const args = `{"voice_id":"demo","text":"你好","speed":1.25,"output":"问候.wav"}`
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
				if _, e = s.Call(ctx, privateVoiceTool, []byte(args)); e == nil {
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
			if e != nil || len(tools) != 3 || tools[2].Name != privateVoiceTool || !desktopEphemeral(privateVoiceTool) {
				t.Fatal(e, len(tools))
			}

			schema, _ := json.Marshal(tools)
			if strings.Contains(string(schema), "private-voice") || strings.Contains(string(schema), "mine.json") {
				t.Fatal("exposed registration")
			}
			if _, e = caller.Call(ctx, privateVoiceTool, []byte(strings.Replace(args, "demo", "private-voice", 1))); e == nil {
				t.Fatal("unapproved voice")
			}
			out, e := caller.Call(ctx, privateVoiceTool, []byte(args))
			if e != nil || !strings.Contains(out, "speech_job_id") || !strings.Contains(out, "task_id") {
				t.Fatal("missing receipt", e)
			}
			if st, e := os.Stat(filepath.Join(q.Directory, "问候.wav")); e != nil || st.Size() <= 44 {
				t.Fatal("missing product", e)
			}
			m.config.AI.Source = map[string]string{"station": "independent", "independent": "station"}[source]
			if s.ValidateGenerationSources(ctx) == nil {
				t.Fatal("source switch retained grant")
			}
		})
	}
}
