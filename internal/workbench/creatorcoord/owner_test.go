package creatorcoord

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestCreatorOwnershipAcrossProcesses(t *testing.T) {
	if root := os.Getenv("AHS_TEST_AUTOMATION_OWNER"); root != "" {
		if _, err := Claim(root, "douyin", "account"); !errors.Is(err, ErrBusy) {
			t.Fatal("duplicate worker", err)
		}
		for _, item := range [][2]string{{"douyin", "another"}, {"bilibili", "account"}} {
			release, err := Claim(root, item[0], item[1])
			if err != nil {
				t.Fatal(err)
			}
			release()
		}
		return
	}
	root := t.TempDir()
	release, err := Claim(root, "douyin", "account")
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(os.Args[0], "-test.run=^TestCreatorOwnershipAcrossProcesses$")
	c.Env = append(os.Environ(), "AHS_TEST_AUTOMATION_OWNER="+root)
	out, err := c.CombinedOutput()
	release()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	done, err := Claim(root, "douyin", "account")
	if err != nil {
		t.Fatal(err)
	}
	done()
}
