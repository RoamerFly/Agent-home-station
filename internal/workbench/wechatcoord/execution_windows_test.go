package wechatcoord

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
)

type syntheticLogin string

func (s syntheticLogin) ExecutionScope(context.Context) (string, error) { return string(s), nil }
func TestWechatOwnerProcesses(t *testing.T) {
	ctx := context.Background()
	login := syntheticLogin("synthetic A")
	if os.Getenv("AHS_TEST_WECHAT_LOCK") == "child" {
		if _, e := Claim(ctx, login); !errors.Is(e, ErrBusy) {
			t.Fatal(e)
		}
		other, e := Claim(ctx, syntheticLogin("synthetic B"))
		if e != nil {
			t.Fatal(e)
		}
		other.Close()
		return
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	lease, e := Claim(ctx, login)
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestWechatOwnerProcesses$")
	cmd.Env = append(os.Environ(), "AHS_TEST_WECHAT_LOCK=child")
	out, e := cmd.CombinedOutput()
	lease.Close()
	if e != nil {
		t.Fatalf("%v %s", e, out)
	}
	resumed, e := Claim(ctx, login)
	if e != nil {
		t.Fatal(e)
	}
	defer resumed.Close()
	if !errors.Is(Verify(ctx, syntheticLogin("synthetic B"), resumed.Scope), ErrChanged) {
		t.Fatal("accepted different login")
	}
}
