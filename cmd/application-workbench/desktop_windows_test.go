//go:build workbench_bilibili

package main

import (
	"io"
	"testing"
)

func TestDesktopArgumentRouting(t *testing.T) {
	checkCreatorConsole(t, creatorDesktop{})
	t.Setenv("LOCALAPPDATA", t.TempDir())
	saved := openDesktop
	defer func() { openDesktop = saved }()
	var calls []bool
	openDesktop = func(id string, stdio bool, _ io.Writer) error {
		if id != "bilibili" {
			t.Fatal(id)
		}
		calls = append(calls, stdio)
		return nil
	}
	for _, args := range [][]string{nil, {"--desktop-stdio"}} {
		if err := run("bilibili", "Bilibili.exe", args, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 2 || calls[0] || !calls[1] {
		t.Fatal(calls)
	}
	if err := run("bilibili", "Bilibili.exe", []string{"--desktop-stdio", "--comments"}, io.Discard, io.Discard); err == nil {
		t.Fatal("mixed desktop and CLI arguments")
	}
}
