package admin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/workbench/projectbridge"
)

func TestDesktopProjectTranscript(t *testing.T) { testDesktopSpeech(t, false) }
func TestDesktopProjectSynthesis(t *testing.T)  { testDesktopSpeech(t, true) }
func testDesktopSpeech(t *testing.T, speech bool) {
	root, resources := os.Getenv("AHS_ASR_PREVIEW_ROOT"), os.Getenv("AHS_ASR_RESOURCES")
	if root == "" || resources == "" {
		t.Skip("use audio.cpp, project preview and synthetic sample.wav")
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	dir := t.TempDir()
	native := &desktopProjectNative{login: "synthetic-login"}
	cfg := defaults()
	cfg.PrivateEnabled = true
	cfg.Companion.Enabled = true
	cfg.AI = &DesktopAI{Source: "station", Grant: "test-grant"}
	cfg.DirectIDs = []string{"owner"}
	a := agentDefaults()
	a.Host.Mode = "read"
	if speech {
		a.Host.Mode = "files"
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
	project := t.TempDir()
	sample, e := os.ReadFile(filepath.Join(root, "sample.wav"))
	if !speech && (e != nil || os.WriteFile(filepath.Join(project, "sample.wav"), sample, 0600) != nil) {
		t.Fatal("sample")
	}
	q := desktopApproval{Action: "inspect-asr", Thread: "owner", Program: view["approval"].(projectbridge.Program), Pin: view["pin"].(string), Resources: resources, Directory: project, Ops: []string{"read"}}
	name := privateASRTool
	if speech {
		q.Action = "inspect-tts"
		q.Ops = []string{"create"}
		name = privateTTSTool
	}
	info, e := p.action(ctx, q)
	if e != nil {
		t.Fatal(e)
	}
	if speech {
		q.TTS = info.(asrbridge.Approval)
	} else {
		q.ASR = info.(asrbridge.Approval)
	}
	q.Action = "grant"
	if _, e = p.action(ctx, q); e != nil {
		t.Fatal(e)
	}
	m.config.Enabled = true
	in := companion.Input{Channel: "wechat", Account: "test", Thread: "owner", Sender: "owner", TraceID: "trace", MessageTime: time.Now().Add(time.Second).Format(time.RFC3339Nano)}
	tools := m.stationConversationTools(nil, *m.config.AI)
	tools.SetTrace(in)
	listed, e := tools.List(ctx)
	if e != nil || len(listed) != 3 || !tools.EphemeralToolResult(name) {
		t.Fatal(e, len(listed))
	}
	if speech {
		if _, e = tools.Call(ctx, privateASRTool, []byte(`{"path":"a.wav"}`)); e == nil {
			t.Fatal("unexpected read permission")
		}
		text, e := tools.Call(ctx, name, []byte(`{"text":"你好。","output":"问候.wav"}`))
		if e != nil || !strings.Contains(text, "task_id") {
			t.Fatal(e, text)
		}
		if stat, e := os.Stat(filepath.Join(project, "问候.wav")); e != nil || stat.Size() <= 44 {
			t.Fatal(e)
		}
	} else {
		if _, e = tools.Call(ctx, privateASRTool, []byte(`{"path":"sample.wav","model":"alternate"}`)); e == nil {
			t.Fatal("model override accepted")
		}
		text, e := tools.Call(ctx, privateASRTool, []byte(`{"path":"sample.wav","language":"zh","limit":2}`))
		if e != nil || !strings.Contains(text, `"next_offset":2`) || !strings.Contains(text, `"complete":false`) {
			t.Fatal(e, text)
		}
	}
	m.config.AI.Source = "independent"
	if tools.ValidateGenerationSources(ctx) == nil {
		t.Fatal("source switch retained grant")
	}
}
