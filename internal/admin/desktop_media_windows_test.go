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
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/mediabridge/mediatest"
	"wechat-bot/internal/workbench/projectbridge"
)

func TestDesktopProjectMedia(t *testing.T) {
	root := os.Getenv("AHS_MEDIA_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_MEDIA_PREVIEW_ROOT to extracted project and media tools")
	}
	for _, source := range []string{"independent", "station"} {
		t.Run(source, func(t *testing.T) {
			f := mediatest.Start(t)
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
			a.Host.Mode = "read"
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

			q := desktopApproval{Action: "inspect-media", Thread: "owner", Program: view["approval"].(projectbridge.Program), Pin: view["pin"].(string), Resources: f.Config, Directory: f.Project}
			result, e = p.action(ctx, q)
			if e != nil {
				t.Fatal(e)
			}
			review := result.(mediabridge.Review)
			raw, _ := json.Marshal(review)
			if len(review.Services) != 3 || strings.Contains(string(raw), f.Key) {
				t.Fatal("bad review")
			}
			q.Action = "grant"
			q.Media = review.Approval
			q.Media.Image = source == "independent"
			q.Media.Audio, q.Media.Transcribe = !q.Media.Image, !q.Media.Image
			q.Ops = []string{"list"}
			if _, e = p.action(ctx, q); e == nil {
				t.Fatal("missing read")
			}
			q.Ops = []string{"read"}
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
				if _, e = s.Call(ctx, privateMediaTool, []byte(mediatest.Images)); e == nil {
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
			if e != nil || len(tools) != 3 || tools[2].Name != privateMediaTool || !desktopEphemeral(privateMediaTool) {
				t.Fatal(e, len(tools))
			}
			call := func(args string) (string, error) { return caller.Call(ctx, privateMediaTool, []byte(args)) }
			check := func(args string, expected ...string) {
				t.Helper()
				out, e := call(args)
				if e != nil || strings.Contains(out, f.Key) {
					t.Fatal("call failed", e)
				}
				for _, want := range expected {
					if !strings.Contains(out, want) {
						t.Fatal("missing", want)
					}
				}
			}
			args := mediatest.Images
			if q.Media.Image {
				if _, e = call(mediatest.Audio); e == nil {
					t.Fatal("audio not approved")
				}
				check(args, "图片样例", "partial", "total_tokens")
				if f.Images.Load() != 1 || f.Audio.Load() != 0 {
					t.Fatal("image requests")
				}
			} else {
				args = mediatest.Audio
				if _, e = call(mediatest.Images); e == nil {
					t.Fatal("image not approved")
				}
				check(args, "听辨样例")
				check(mediatest.Transcribe, "转写样例")
				if f.Images.Load() != 0 || f.Audio.Load() != 1 || f.Transcripts.Load() != 1 {
					t.Fatal("audio requests")
				}
			}
			if e = os.WriteFile(f.Config, []byte("{}"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = call(args); e == nil {
				t.Fatal("changed configuration")
			}
			m.config.AI.Source = map[string]string{"station": "independent", "independent": "station"}[source]
			if s.ValidateGenerationSources(ctx) == nil {
				t.Fatal("source switch retained grant")
			}
		})
	}
}
