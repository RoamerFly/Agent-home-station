package comfyui

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestProgressReadsOnlyTheSelectedPrompt(t *testing.T) {
	ref := prepareFixture(t).Ref()
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/queue":
			fmt.Fprintf(w, `{"queue_running":[[0,%q,{}]],"queue_pending":[[1,"other",{}]]}`, ref.ID)
		case "/ws":
			if r.URL.Query().Get("clientId") != ref.ID {
				t.Errorf("wrong progress client: %s", r.URL)
			}
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]any{"type": "progress", "data": map[string]any{"prompt_id": "other", "node": "9", "value": 20, "max": 20}})
			_ = conn.WriteJSON(map[string]any{"type": "progress_state", "data": map[string]any{"prompt_id": ref.ID, "nodes": map[string]any{"9": map[string]any{"state": "running", "value": 6, "max": 20}}}})
		default:
			t.Errorf("unexpected route %s", r.URL)
		}
	})
	got, err := client.Progress(context.Background(), ref)
	if err != nil || !got.Available || got.NodeID != "9" || got.Step != 6 || got.TotalSteps != 20 || got.NodePercent != 30 {
		t.Fatalf("progress=%+v, err=%v", got, err)
	}
}

func TestProgressReturnsQueuePositionWithoutWebsocket(t *testing.T) {
	ref := prepareFixture(t).Ref()
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/queue") {
			t.Errorf("unexpected route %s", r.URL)
		}
		fmt.Fprintf(w, `{"queue_running":[],"queue_pending":[[1,"other",{}],[2,%q,{}]]}`, ref.ID)
	})
	got, err := client.Progress(context.Background(), ref)
	if err != nil || !got.Available || got.QueuePosition != 2 || got.TotalSteps != 0 {
		t.Fatalf("queued progress=%+v, err=%v", got, err)
	}
}

func TestProgressRetainsSamplingUpdateBetweenQueries(t *testing.T) {
	ref := prepareFixture(t).Ref()
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/queue":
			fmt.Fprintf(w, `{"queue_running":[[0,%q,{}]],"queue_pending":[]}`, ref.ID)
		case "/ws":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]any{"type": "progress", "data": map[string]any{"prompt_id": ref.ID, "node": "12", "value": 3, "max": 15}})
			_, _, _ = conn.ReadMessage()
		default:
			t.Errorf("unexpected route %s", r.URL)
		}
	})
	stop := client.watchProgress(context.Background(), ref)
	defer stop()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := client.Progress(context.Background(), ref)
		if err != nil {
			t.Fatal(err)
		}
		if got.Step == 3 && got.TotalSteps == 15 && got.NodePercent == 20 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("sampling update not retained: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOwnedSubmitSubscribesBeforeQueueing(t *testing.T) {
	prepared := prepareFixture(t)
	ref := prepared.Ref()
	connected := make(chan *websocket.Conn, 1)
	base, port := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/system_stats":
			fmt.Fprint(w, `{"system":{"comfyui_version":"0.45.0"}}`)
		case "/ws":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			connected <- conn
			defer conn.Close()
			_, _, _ = conn.ReadMessage()
		case "/prompt":
			select {
			case conn := <-connected:
				_ = conn.WriteJSON(map[string]any{"type": "progress", "data": map[string]any{"prompt_id": ref.ID, "node": "7", "value": 9, "max": 18}})
			default:
				t.Error("prompt queued before progress subscription")
			}
			fmt.Fprintf(w, `{"prompt_id":%q}`, ref.ID)
		case "/queue":
			fmt.Fprintf(w, `{"queue_running":[[0,%q,{}]],"queue_pending":[]}`, ref.ID)
		default:
			t.Errorf("unexpected route %s", r.URL)
		}
	})
	defer base.CloseIdleConnections()
	client, err := NewOwnedClient(port, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	if err := client.Submit(context.Background(), prepared); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := client.Progress(context.Background(), ref)
		if err != nil {
			t.Fatal(err)
		}
		if got.Step == 9 && got.TotalSteps == 18 && got.NodePercent == 50 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("submitted progress not cached: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
