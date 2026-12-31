package linuxnative

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestProtectionBlocksTransportAndIsolatesAccounts(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// A generic success or a reply for a sibling must never confirm a transition.
		_, _ = w.Write([]byte(`{"id":"one-other","autoConnect":false,"state":"disconnected","trustRetained":false}`))
	}))
	defer server.Close()
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("synthetic-test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewAdmin(Config{URL: server.URL, Account: "one", TokenFile: token})
	if err != nil {
		t.Fatal(err)
	}
	s.BindProtection(func() bool { return true }, 0, nil)
	for _, op := range []struct{ method, path string }{
		{"POST", "/sends"}, {"GET", "/events"}, {"POST", "/uploads"}, {"POST", "/jobs/original/retry"},
		{"POST", "/auth/login"}, {"POST", "/auth/logout"}, {"POST", "/auth/forget-credentials"},
		{"GET", "/threads/room/messages"}, {"DELETE", ""},
	} {
		if _, err := s.do(t.Context(), op.method, s.accountPath()+op.path, nil, ""); !errors.Is(err, ErrWriteNotAdmitted) {
			t.Errorf("%v %v", op, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("protected request reached native transport")
	}
	other, err := s.ForAccount("one-other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.Status(t.Context()); err != nil || calls.Load() != 1 {
		t.Fatal("sibling blocked", err)
	}
	if s.SetAutoConnect(t.Context(), false) == nil || s.DisconnectRetainingTrust(t.Context()) == nil || calls.Load() != 3 {
		t.Fatal("invalid acknowledgement accepted")
	}
}

func TestProtectionPushRequiresCurrentSignal(t *testing.T) {
	s := &Sender{onAuthRequired: func(int64) {}}
	event := Event{Kind: "account.push", Cursor: "1"}
	event.Data.PushState = "reconnecting"
	event.Data.PushReason = "auth_required"
	recovery := event
	recovery.Cursor = "2"
	recovery.Data.PushState = "connected"
	if notify, _ := s.observePush([]Event{event, recovery}); notify != nil {
		t.Fatal("already recovered")
	}
	if notify, _ := s.observePush([]Event{event}); notify != nil {
		t.Fatal("stale event")
	}
	event.Cursor = "3"
	if notify, n := s.observePush([]Event{event}); notify == nil || n != 3 {
		t.Fatal("fresh signal not recognized")
	}
}

func TestRetryLimitNotification(t *testing.T) {
	s := &Sender{}
	var stopped int64
	s.BindRetryLimit(func(n int64) { stopped = n })
	e := Event{Kind: "account.push", Cursor: "5"}
	e.Data.PushState = "reconnecting"
	e.Data.PushReason = "retry_limit"
	fn, n := s.observePush([]Event{e})
	if fn == nil {
		t.Fatal("missing retry limit")
	}
	fn(n)
	if stopped != 5 {
		t.Fatal(stopped)
	}
	if fn, _ := s.observePush([]Event{e}); fn != nil {
		t.Fatal("replayed retry limit")
	}
}
