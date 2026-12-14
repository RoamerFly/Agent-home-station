package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"wechat-bot/internal/linuxnative"

	"wechat-bot/internal/companion"
)

// Both databases contain the same contact. An old browser must never repair
// the other source's copy, even when it knows the local scope ID and hash.
func TestDesktopMemoryRepairs(t *testing.T) {
	f := setup(t)
	f.login()
	m := f.manager
	m.bridge = testDesktopBridge{windowsBridge{t.TempDir()}}
	m.config.AI = &DesktopAI{Source: "independent"}
	m.config.Companion.Permissions.Remember = true
	m.agent.settings.OwnerIDs = []string{"bob"}
	m.agent.settings.PrivilegedThreads = []string{"filehelper"}
	m.setState("disabled")
	cfg := m.Config().Config
	in := companion.Input{Channel: "wechat", Account: "test", Thread: "filehelper", Sender: "alice", TraceID: "original", Text: "你爸刚刚打来电话。", Mode: "direct"}
	observe := func(store *companion.Store, v companion.Input) {
		t.Helper()
		if e := store.Observe(v, cfg.Companion, time.Now()); e != nil {
			t.Fatal(e)
		}
	}
	observe(m.memory, in)
	id := companion.ScopeID(in.Channel, in.Account, in.Thread)
	cfg.AI.Source = "station"
	if _, e := m.Save(ConfigInput{Config: cfg}); e != nil {
		t.Fatal(e)
	}
	store, release, e := m.acquireStationMemory(m.currentWorkerStateDir())
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	observe(store, in)
	scope := id + "." + m.desktopRoundScope()
	path := "/api/memory/" + scope
	req := func(method, suffix string, body any, want int) []byte {
		t.Helper()
		status, data, _ := f.request(method, path+suffix, body, true, true)
		if status != want {
			t.Fatalf("%s %s got %d want %d: %.300s", method, suffix, status, want, data)
		}
		return data
	}
	page, err := store.SearchMemory(t.Context(), companion.MemoryQuery{Scopes: []string{id}, Originals: true})
	if err != nil || len(page.Items) != 1 {
		t.Fatal(err, page)
	}
	ev := page.Items[0].Event
	ownerList := req("GET", "/relationship-correction", nil, 200)
	if !bytes.Contains(ownerList, []byte("bob")) {
		t.Fatal(string(ownerList))
	}
	a := companion.MemoryAssertion{Subject: "bob", Predicate: "father", Object: "relative:bob:father", SubjectBasis: "speaker", SubjectText: "我", ObjectBasis: "relative", ObjectText: "爸爸", PredicateText: "爸爸"}
	correction := map[string]any{"requester": "mallory", "original_event_id": ev.ID, "expected_revision": ev.Revision, "detail": "这里说的是我的爸爸", "assertions": []companion.MemoryAssertion{a}}
	req("POST", "/relationship-correction", correction, 403)
	correction["requester"] = "bob"
	correction["expected_revision"] = ev.Revision + 1
	req("POST", "/relationship-correction", correction, 409)
	correction["expected_revision"] = ev.Revision
	saved := req("POST", "/relationship-correction", correction, 200)
	if !bytes.Contains(saved, []byte(`"state":"corrected"`)) {
		t.Fatal("missing correction", string(saved))
	}
	for _, thread := range []string{"filehelper", "other"} {
		bad := in
		bad.Text = "private-conflicted-text"
		bad.Thread = thread
		bad.TraceID = "bad-" + thread
		bad.Source = &companion.SourceRef{MessageID: bad.TraceID, Integrity: "conflicted"}
		observe(store, bad)
	}
	conflict := "/source-conflicts"
	var match companion.SourceAudit
	after := ""
	for n := 0; ; n++ {
		if n > 6 {
			t.Fatal("cursor loop")
		}
		raw := req("GET", conflict+"?limit=1&after="+after, nil, 200)
		var p companion.SourceReviewPage
		if json.Unmarshal(raw, &p) != nil || p.Scanned != 1 || bytes.Contains(raw, []byte("private-conflicted-text")) {
			t.Fatal(string(raw))
		}
		for _, item := range p.Items {
			if item.Scope != scope || item.Trace != "bad-filehelper" || item.Reviewed || match.EventID != "" {
				t.Fatalf("wrong scope: %+v", item)
			}
			match = item.SourceAudit
		}
		if p.Next == "" {
			break
		}
		after = p.Next
	}
	if match.EventID == "" {
		t.Fatal("missing source conflict")
	}
	submit := func(item companion.SourceAudit, want int) {
		t.Helper()
		req("POST", conflict, map[string]any{"items": []companion.SourceAudit{item}}, want)
	}
	bad := match
	bad.Hash = "stale"
	submit(bad, 409)
	bad = match
	bad.Scope = id
	submit(bad, 403)
	healthy := companion.SourceAudit{Scope: scope, EventID: ev.ID, Trace: ev.Trace, Revision: ev.Revision, Hash: ev.Hash, Reason: "source_identity_conflict"}
	req("POST", conflict, map[string]any{"items": []companion.SourceAudit{match, healthy}}, 409)
	m.setState("running")
	submit(match, 409)
	m.setState("disabled")
	submit(match, 200)
	if raw := req("GET", conflict, nil, 200); !bytes.Contains(raw, []byte(`"reviewed":true`)) {
		t.Fatal(string(raw))
	}
	submit(match, 409)
	cfg = m.Config().Config
	cfg.AI.Source = "independent"
	if _, err = m.Save(ConfigInput{Config: cfg}); err != nil {
		t.Fatal(err)
	}
	req("GET", conflict, nil, 409)
	submit(match, 409)
	req("POST", "/relationship-correction", correction, 409)
	path = "/api/memory/" + id + "." + m.desktopRoundScope()
	if raw := req("GET", conflict, nil, 200); !bytes.Contains(raw, []byte(`"scanned":1`)) || !bytes.Contains(raw, []byte(`"items":[]`)) {
		t.Fatal(string(raw))
	}
}

type repairFixtureNative struct {
	Native
	login string
	msg   linuxnative.Message
	calls int
}

func (n *repairFixtureNative) ExecutionScope(context.Context) (string, error) { return n.login, nil }
func (n *repairFixtureNative) Message(context.Context, string) (linuxnative.Message, error) {
	n.calls++
	return n.msg, nil
}

func TestDesktopRestoreReviewedCollision(t *testing.T) {
	f := setup(t)
	f.login()
	m := f.manager
	m.bridge = testDesktopBridge{windowsBridge{t.TempDir()}}
	m.config.AI = &DesktopAI{Source: "station", Revision: "test", Grant: "synthetic"}
	m.config.Companion.Permissions.Remember = true
	m.setState("disabled")
	now := time.Now().UTC().Truncate(time.Second)
	msg := linuxnative.Message{AccountID: "test", ThreadID: "filehelper", SenderID: "new-person", Direction: "incoming", Type: 1, ID: "row-1", CreatedAt: now.Format(time.RFC3339), ServerID: "server-1", Body: "new synthetic message"}
	native := &repairFixtureNative{Native: m.native, login: "test-login", msg: msg}
	m.native = native
	if err := m.bindWechatExecution(t.TempDir(), fmt.Sprintf("%x", sha256.Sum256([]byte(native.login)))); err != nil {
		t.Fatal(err)
	}
	dir := m.currentWorkerStateDir()
	store, release, e := m.acquireStationMemory(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	id := companion.ScopeID("wechat", "test", msg.ThreadID)
	in := companion.Input{Channel: "wechat", Account: "test", Thread: msg.ThreadID, Sender: "old-person", TraceID: msg.ID, Text: "legacy original", MessageTime: now.Add(-time.Hour).Format(time.RFC3339)}
	if e = store.Observe(in, m.config.Companion, now); e != nil {
		t.Fatal(e)
	}
	in.Text = msg.Body
	in.Sender = msg.SenderID
	in.MessageTime = msg.CreatedAt
	in.Source = &companion.SourceRef{MessageID: msg.ID, ServerID: msg.ServerID, InstanceID: store.SourceInstanceID(), Integrity: "conflicted"}
	if e = store.Observe(in, m.config.Companion, now); e != nil {
		t.Fatal(e)
	}
	page, e := store.ReviewScopeSources(t.Context(), id, "", 10)
	if e != nil || len(page.Items) != 1 {
		t.Fatalf("expected automatic collision: %+v %v", page, e)
	}
	item := page.Items[0].SourceAudit
	item.Scope = id + "." + m.desktopRoundScope()
	restore := func(want int) {
		t.Helper()
		code, data, _ := f.request("POST", "/api/memory/"+item.Scope+"/restore-conflict", item, true, true)
		if code != want {
			t.Fatalf("got %d want %d: %s", code, want, data)
		}
	}
	native.login = "other"
	restore(409)
	if native.calls != 0 {
		t.Fatal("foreign account queried")
	}
	native.login = "test-login"
	restore(409)
	data, _ := json.Marshal(msg)
	entry := map[string]any{"event": map[string]any{"data": map[string]string{"messageId": msg.ID, "threadId": msg.ThreadID, "direction": "incoming"}}, "received_recorded": true, "history_hash": fmt.Sprintf("%x", sha256.Sum256(data))}
	state, _ := json.Marshal(map[string]any{"version": 2, "server": "fixture", "account": "test", "inbox": []any{entry}})
	if e = os.WriteFile(filepath.Join(dir, "messages-v2.json"), state, 0600); e != nil {
		t.Fatal(e)
	}
	native.msg.Body = "changed projection"
	restore(409)
	native.msg = msg
	restore(200)
	ev, e := store.ReadEvent(t.Context(), []string{id}, item.EventID)
	if e != nil || ev.Revision != item.Revision+1 || ev.Text != msg.Body {
		t.Fatal("incorrect restored message", e, ev)
	}
	restore(409)
}
