package station

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/workbench/wechatcoord"
)

func TestStationWechatExecutionHandoff(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	var changed atomic.Bool
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes.Add(1)
			w.WriteHeader(400)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/v1/accounts/")
		scope := strings.Repeat("a", 64)
		if changed.Load() {
			scope = strings.Repeat("b", 64)
		}
		json.NewEncoder(w).Encode(map[string]any{"id": id, "authenticated": true, "connection": "online", "executionScope": scope})
	}))
	defer server.Close()
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("synthetic-test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	sender := func(slot string) *linuxnative.Sender {
		native, err := linuxnative.New(linuxnative.Config{URL: server.URL, Account: slot, TokenFile: token})
		if err != nil {
			t.Fatal(err)
		}
		return native
	}
	w := &stationWechatWorker{dir: t.TempDir()}
	other := sender("desktop")
	ctx := t.Context()
	desktop, err := wechatcoord.Claim(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := w.claimExecution(ctx, nil, sender("station")); !errors.Is(err, wechatcoord.ErrBusy) {
		t.Fatalf("other slot not blocked: %v", err)
	}
	if _, err := wechatcoord.Bind(t.TempDir(), desktop.Dir, desktop.Digest, nil); err != nil {
		t.Fatal(err)
	}
	desktop.Close()
	life := wechatapp.NewWorkerLifecycle(nil)
	defer life.BeginShutdown()
	var queue string
	run, err := life.Start(func(ctx context.Context, run *wechatapp.WorkerRun) error {
		native := sender("station")
		_, dir, release, err := w.claimExecution(ctx, run, native)
		if err != nil {
			return err
		}
		defer release()
		queue = dir
		if _, err := wechatcoord.Claim(ctx, other); !errors.Is(err, wechatcoord.ErrBusy) {
			t.Errorf("station not exclusive: %v", err)
		}
		changed.Store(true)
		if _, err := native.RetryMediaJob(ctx, "test"); !errors.Is(err, linuxnative.ErrWriteNotAdmitted) {
			t.Errorf("wrong write result: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-run.Done()
	if run.Status(false) != "identity_unverified" || writes.Load() != 0 || queue == "" || queue == w.queueDir() {
		t.Fatalf("unsafe handoff %s %d %s", run.Status(false), writes.Load(), queue)
	}
	if _, _, _, err := w.claimExecution(ctx, nil, sender("station")); !errors.Is(err, wechatcoord.ErrChanged) {
		t.Fatalf("unexpected account accepted: %v", err)
	}
	changed.Store(false)
	_, next, stop, err := w.claimExecution(ctx, run, sender("station"))
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if next != queue {
		t.Fatal("restart lost cursor")
	}
}
