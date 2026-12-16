package wechatdesktop

import (
	"net"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSocketBelongsToLiveChild(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	accepted, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	c := child{process: windows.CurrentProcess(), pid: uint32(os.Getpid())}
	if err := c.verifyPeer(conn); err != nil {
		t.Fatal(err)
	}
	c.pid++
	if err := c.verifyPeer(conn); err == nil {
		t.Fatal("accepted a different socket owner")
	}
}

func TestNativeConfigurationPreserved(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = prepareNative(root); err != nil {
		t.Fatal(err)
	}
	path := "native/" + configName
	if err = root.WriteFile(path, []byte("unrecognized"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = prepareNative(root); err == nil {
		t.Fatal("accepted changed settings")
	}
	if got, err := root.ReadFile(path); err != nil || string(got) != "unrecognized" {
		t.Fatal("settings overwritten", err)
	}
}
