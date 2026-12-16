package main

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"testing"
)

func TestConfirmedExit(t *testing.T) {
	if os.Getenv("AHS_EXIT_FIXTURE") == "1" {
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
		os.Exit(7)
	}
	if confirmedExit(windows.InvalidHandle) || confirmedExit(windows.CurrentProcess()) {
		t.Fatal("unknown or active process ignored")
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestConfirmedExit$")
	cmd.Env = append(os.Environ(), "AHS_EXIT_FIXTURE=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if cmd.ProcessState == nil {
			cmd.Wait()
		}
	}()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if confirmedExit(h) {
		t.Fatal("running child ignored")
	}
	in.Close()
	if err := cmd.Wait(); err == nil || cmd.ProcessState.ExitCode() != 7 || !confirmedExit(h) {
		t.Fatal("exit not confirmed", err)
	}
}
