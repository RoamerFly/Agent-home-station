package linuxnative

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestOwnedDaemonTransportAndShutdown(t *testing.T) {
	proof := DaemonStatus{PID: 23, ServerID: "example", OwnershipGeneration: "gen1", DataDirectory: "test"}
	var calls, stops atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer local-fixture" {
			t.Error("missing test authorization")
		}
		switch r.URL.Path {
		case "/v1/status":
			json.NewEncoder(w).Encode(proof)
		case "/v1/daemon/shutdown":
			stops.Add(1)
			var body map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 3 || body["pid"] != float64(proof.PID) || body["serverId"] != proof.ServerID || body["ownershipGeneration"] != proof.OwnershipGeneration {
				t.Error("wrong shutdown proof")
			}
		case "/v1/accounts/desktop":
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"code":"account_not_found"}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	token := filepath.Join(t.TempDir(), "test")
	if err := os.WriteFile(token, []byte("local-fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{URL: srv.URL, TokenFile: token, Account: "desktop", VerifyPeer: func(net.Conn) error { return errors.New("foreign") }}
	rejected, err := NewAdmin(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = rejected.DaemonStatus(ctx); err == nil || calls.Load() != 0 {
		t.Fatal("credential reached foreign service")
	}
	var checked atomic.Int32
	cfg.VerifyPeer = func(net.Conn) error { checked.Add(1); return nil }
	client, err := NewAdmin(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Status(ctx); !errors.Is(err, ErrAccountNotFound) {
		t.Fatal("wrong missing account result", err)
	}
	other, err := client.ForAccount("other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Status(ctx); err == nil || errors.Is(err, ErrAccountNotFound) {
		t.Fatal("generic 404 accepted as new profile")
	}
	for _, change := range []func(*DaemonStatus){
		func(s *DaemonStatus) { s.PID++ }, func(s *DaemonStatus) { s.ServerID = "other" }, func(s *DaemonStatus) { s.OwnershipGeneration = "gen2" }, func(s *DaemonStatus) { s.DataDirectory = "elsewhere" },
	} {
		wrong := proof
		change(&wrong)
		if err = client.ShutdownOwnedDaemon(ctx, wrong); err == nil || stops.Load() != 0 {
			t.Fatal("shutdown attempted after identity changed")
		}
	}
	before := checked.Load()
	if err = client.ShutdownOwnedDaemon(ctx, proof); err != nil || stops.Load() != 1 || checked.Load() == before {
		t.Fatal("shutdown failed or write peer was not verified", err)
	}
}
