package admin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

type historyNativeStub struct {
	desktopProjectNative
	nativeTools
	sends []linuxnative.ToolSend
}

func (n *historyNativeStub) LookupSend(context.Context, string) (linuxnative.ToolStatus, error) {
	return linuxnative.ToolStatus{}, linuxnative.ErrToolNotFound
}
func (n *historyNativeStub) Submit(_ context.Context, r linuxnative.ToolSend) (linuxnative.ToolStatus, error) {
	n.sends = append(n.sends, r)
	return linuxnative.ToolStatus{ThreadID: r.ThreadID, ID: "local", ServerID: "synthetic", State: "accepted", Kind: r.Kind}, nil
}

func TestStationHistoryAndPrivateRoute(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	dir := t.TempDir()
	native := &historyNativeStub{desktopProjectNative: desktopProjectNative{login: "fake-login"}}
	cfg := defaults()
	cfg.Enabled, cfg.PrivateEnabled, cfg.Companion.Enabled = true, true, true
	cfg.Companion.Permissions.Remember = true
	cfg.Companion.Permissions.ReplyText = true
	cfg.Companion.Permissions.ObserveGroups = true
	cfg.AI = &DesktopAI{Source: "station", Grant: "test-grant", Revision: "test-station"}
	cfg.DirectIDs = []string{"owner", "other"}
	cfg.GroupRules = []GroupRule{{ID: "room@chatroom", Name: "工作群"}}
	settings := agentDefaults()
	settings.OwnerIDs = []string{"owner"}
	settings.PrivilegedThreads = []string{"*"}
	settings.CrossConversation = true
	m := &Manager{native: native, dir: dir, stateDir: filepath.Join(dir, "state"), bridge: projectTestBridge{windowsBridge{dir}}, config: cfg, agent: &agentControl{settings: settings}, execution: &wechatExecution{ctx: ctx, cancel: cancel, client: native, scope: native.login}}
	store, err := companion.NewStore(filepath.Join(dir, "linked"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	observe := func(sender, thread, trace string) companion.Input {
		now := time.Now()
		in := companion.Input{Channel: "wechat", Account: "test", Thread: thread, Sender: sender, IsGroup: strings.HasSuffix(thread, "@chatroom"), TraceID: trace, Mode: "direct", Text: "合成资料" + trace, MessageTime: now.Format(time.RFC3339Nano)}
		in.Source = &companion.SourceRef{InstanceID: store.SourceInstanceID(), MessageID: trace, ServerID: "server-" + trace, Sender: sender, MessageType: 3, Revision: 1, OccurredAt: in.MessageTime}
		if sender == "other" {
			in.IncomingMedia = []companion.IncomingMediaRef{{Source: *in.Source, Kind: "image", Filename: "example.png", AssetID: "secret-asset", UploaderID: sender, Observation: "图片中的雨伞", ObservationState: "observed", ObservationVersion: 1}}
		}
		if err := store.Observe(in, cfg.Companion, now); err != nil {
			t.Fatal(err)
		}
		in.Source, _ = store.SourceForInput(in)
		if in.Source == nil {
			t.Fatal("missing synthetic source")
		}
		return in
	}
	in := observe("owner", "room@chatroom", "ask")
	observe("hidden", "hidden", "denied")
	other := observe("other", "other", "image")
	other.RequestScopedReply = true
	if err := store.AcceptedDelivery(other, "restricted-answer", "receipt", cfg.Companion, time.Now()); err != nil {
		t.Fatal(err)
	}
	a := m.stationConversationTools(store, *cfg.AI)
	a.SetTrace(in)
	if list, err := a.List(ctx); err != nil || len(list) != 4 {
		t.Fatalf("%v %v", list, err)
	}
	query := func(name, args string) string {
		out, e := a.Call(ctx, name, json.RawMessage(args))
		if e != nil {
			t.Fatalf("%s %s: %v", name, args, e)
		}
		return out
	}
	deny := func(name, args string) {
		if out, e := a.Call(ctx, name, json.RawMessage(args)); e == nil {
			t.Fatalf("unexpected %s: %s", name, out)
		}
	}
	if out := query("wechat_conversations", `{}`); !strings.Contains(out, "工作群") || strings.Contains(out, "hidden") {
		t.Fatal(out)
	}
	deny("wechat_read", `{"thread_id":"hidden"}`)
	deny("wechat_read", `{"scopes":["hidden"]}`)
	if out := query("wechat_read", `{"thread_id":"other"}`); strings.Contains(out, "restricted-answer") {
		t.Fatal(out)
	}
	out := query("wechat_read", `{"thread_id":"other","sender":"other","media_kind":"image"}`)
	var result struct {
		Messages []struct {
			ID       string `json:"event_id"`
			Revision int
		}
	}
	if json.Unmarshal([]byte(out), &result) != nil || len(result.Messages) != 1 || strings.Contains(out, "secret-asset") || strings.Contains(out, "雨伞") {
		t.Fatal(out)
	}
	ev := result.Messages[0]
	args := map[string]any{"event_id": ev.ID, "thread_id": "other", "expected_revision": ev.Revision, "part": "observation", "media_index": 0, "offset": 2, "length": 2}
	raw, _ := json.Marshal(args)
	if part := query("wechat_message_read", string(raw)); !strings.Contains(part, "中的") || !strings.Contains(part, `"next_offset":4`) {
		t.Fatal(part)
	}
	args["expected_revision"] = ev.Revision + 1
	raw, _ = json.Marshal(args)
	deny("wechat_message_read", string(raw))
	id, e := a.RetainToolOutput(ctx, "wechat_read", out)
	if e != nil {
		t.Fatal(e)
	}
	read := `{"result_id":"` + id + `","length":5}`
	query("tool_output_read", read)
	if !a.PrivateReplyRequired() || a.PrivateReplyTarget() != "owner" || !a.RequestScopedMemory() {
		t.Fatal("group exposure")
	}
	for i := 0; i < 2; i++ {
		if err := a.RoutePrivateReply(ctx, []string{"private-result"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(native.sends) != 1 || native.sends[0].ThreadID != "owner" {
		t.Fatal(native.sends)
	}
	files, _ := filepath.Glob(filepath.Join(m.currentWorkerStateDir(), "owner-replies", "*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	body, e := os.ReadFile(files[0])
	if e != nil || strings.Contains(string(body), "private-result") {
		t.Fatal("plaintext receipt")
	}
	if a.RoutePrivateReply(ctx, []string{"different"}) == nil {
		t.Fatal("changed batch")
	}
	m.agent.settings.CrossConversation = false
	deny("wechat_read", `{}`)
	if !a.PrivateReplyRequired() || a.PrivateReplyTarget() != "" || a.RoutePrivateReply(ctx, []string{"private-result"}) == nil {
		t.Fatal("revoked group route")
	}
	m.agent.settings.CrossConversation = true
	a.SetTrace(other)
	deny("wechat_conversations", `{}`)
	a.SetTrace(in)
	deny("tool_output_read", read)
	native.login = "changed"
	deny("wechat_read", `{}`)
	native.login = "fake-login"
	m.config.AI.Source = "independent"
	deny("wechat_read", `{}`)
}
