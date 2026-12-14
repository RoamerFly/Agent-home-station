package admin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

type originalFixture struct {
	repairFixtureNative
	body      string
	transfers int
	corrupt   bool
	after     func()
}

func (n *originalFixture) StreamVerifiedIncomingMedia(_ context.Context, id, kind string, limit int64, dst io.Writer) (linuxnative.VerifiedIncomingMedia, error) {
	if id != n.msg.ID || kind != "file" || limit < int64(len(n.body)) {
		return linuxnative.VerifiedIncomingMedia{}, errOriginal
	}
	n.transfers++
	size, err := io.WriteString(dst, n.body)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(n.body)))
	if n.corrupt {
		digest = "invalid"
	}
	if n.after != nil {
		n.after()
	}
	return linuxnative.VerifiedIncomingMedia{Bytes: int64(size), MIME: "text/plain", Variant: "original", SHA256: digest}, err
}

func TestLinkedOriginalTransfer(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	f := setup(t)
	f.login()
	m := f.manager
	m.bridge = projectTestBridge{windowsBridge{t.TempDir()}}
	cfg := defaults()
	cfg.Enabled, cfg.PrivateEnabled, cfg.Companion.Enabled = true, true, true
	cfg.Companion.Permissions.Remember, cfg.Companion.Permissions.ReplyText, cfg.Companion.Permissions.ObserveGroups = true, true, true
	cfg.DirectIDs = []string{"owner"}
	cfg.GroupRules = []GroupRule{{ID: "team@chatroom", Name: "项目组"}}
	cfg.AI = &DesktopAI{Source: "station", Grant: "test-grant", Revision: "r1"}
	m.config = cfg
	now := time.Now().UTC().Truncate(time.Second)
	msg := linuxnative.Message{AccountID: "test", ThreadID: "team@chatroom", SenderID: "user", Direction: "incoming", Type: 49, ID: "row-1", ServerID: "server-file", CreatedAt: now.Format(time.RFC3339), Body: "<msg><appmsg><title>说明.txt</title><type>6</type></appmsg></msg>"}
	native := &originalFixture{repairFixtureNative: repairFixtureNative{Native: m.native, login: "synthetic", msg: msg}, body: "一二三四🔔六"}
	m.native = native
	if !m.stationAttachmentIntake(msg) {
		t.Fatal("attachment not retained")
	}
	if err := m.bindWechatExecution(t.TempDir(), fmt.Sprintf("%x", sha256.Sum256([]byte(native.login)))); err != nil {
		t.Fatal(err)
	}
	dir := m.currentWorkerStateDir()
	store, release, e := m.acquireStationMemory(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	in := bot.NativeMessageInput(msg)
	in.IsGroup = true
	if e = store.Observe(in, cfg.Companion, now); e != nil {
		t.Fatal(e)
	}
	ref, ok := store.SourceForInput(in)
	if !ok {
		t.Fatal("missing source")
	}
	scope := companion.ScopeID("wechat", "test", msg.ThreadID)
	ev, e := store.ReadEvent(ctx, []string{scope}, ref.EventID)
	if e != nil || len(ev.IncomingMedia) != 1 {
		t.Fatalf("file event: %+v %v", ev, e)
	}
	path := "/api/memory/" + scope + "." + m.desktopRoundScope() + "/sources/" + ev.ID + "/attachment"
	post := func(want int) {
		t.Helper()
		code, body, resp := f.request("POST", path, map[string]any{"expected_revision": ev.Revision, "media_index": 0}, true, true)
		if code != want || code == 200 && (string(body) != native.body || resp.Header.Get("X-Wechat-Variant") != "original" || resp.Header.Get("Cache-Control") != "no-store") || code != 200 && strings.Contains(string(body), native.body) {
			t.Fatalf("%d: %s", code, body)
		}
	}
	post(409)
	if native.transfers != 0 {
		t.Fatal("missing receipt still downloaded")
	}
	data, _ := json.Marshal(msg)
	item := map[string]any{"event": map[string]any{"data": map[string]string{"messageId": msg.ID, "threadId": msg.ThreadID, "direction": "incoming"}}, "received_recorded": true, "history_hash": fmt.Sprintf("%x", sha256.Sum256(data))}
	state, _ := json.Marshal(map[string]any{"version": 2, "server": "server-1", "account": "test", "inbox": []any{item}})
	if e = os.WriteFile(filepath.Join(dir, "messages-v2.json"), state, 0600); e != nil {
		t.Fatal(e)
	}
	post(200)
	native.login = "foreign"
	post(409)
	native.login = "synthetic"
	native.corrupt = true
	post(409)
	native.corrupt = false
	native.after = func() { native.msg.Body = "other" }
	post(409)
	native.after = nil
	native.msg = msg
	m.execution = &wechatExecution{ctx: ctx, cancel: cancel, scope: native.login, client: native}
	defer func() { m.execution = nil }()
	settings := agentDefaults()
	settings.OwnerIDs = []string{"owner"}
	settings.PrivilegedThreads = []string{"owner"}
	settings.CrossConversation = true
	m.agent.settings = settings
	request := companion.Input{Channel: "wechat", Account: "test", Thread: "owner", Sender: "owner", TraceID: "ask"}
	a := m.stationConversationTools(store, *cfg.AI)
	a.SetTrace(request)
	q := map[string]any{"thread_id": msg.ThreadID, "event_id": ev.ID, "expected_revision": ev.Revision, "media_index": 0, "part": "text", "length": 4}
	call := func(success bool) string {
		t.Helper()
		raw, _ := json.Marshal(q)
		result, err := a.Call(ctx, "wechat_file_read", raw)
		if success != (err == nil) {
			t.Fatalf("unexpected result %q err %v", result, err)
		}
		return result
	}
	call(false)
	m.agent.settings.StationOriginals = true
	a.SetTrace(request)
	if out := call(true); !strings.Contains(out, "一二三四") || strings.Contains(out, "🔔") || !a.RequestScopedMemory() {
		t.Fatal(out)
	}
	q["offset"] = 4
	q["expected_sha256"] = fmt.Sprintf("%x", sha256.Sum256([]byte(native.body)))
	if out := call(true); !strings.Contains(out, "🔔六") {
		t.Fatal(out)
	}
	q["part"] = "base64"
	if out := call(true); !strings.Contains(out, `"next_offset":8`) {
		t.Fatal(out)
	}
	native.body = "另一个附件"
	call(false)
	native.after = func() { m.agent.settings.StationOriginals = false }
	q["offset"] = 0
	delete(q, "expected_sha256")
	call(false)
	m.config.AI.Source = "independent"
	post(409)
}
