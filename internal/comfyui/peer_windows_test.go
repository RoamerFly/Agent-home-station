package comfyui

import (
	"net"
	"os"
	"testing"
)

func TestLocalListenerOwnership(t *testing.T) {
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	owner, err := LocalListener(uint16(server.Addr().(*net.TCPAddr).Port))
	if err != nil || owner.PID != uint32(os.Getpid()) || owner.Created == 0 || owner.Verify() != nil {
		t.Fatalf("listener %+v, %v", owner, err)
	}
	changed := owner
	changed.Created++
	if changed.Verify() == nil {
		t.Fatal("reused PID accepted")
	}
	server.Close()
	if owner.Verify() == nil {
		t.Fatal("closed listener accepted")
	}
}
