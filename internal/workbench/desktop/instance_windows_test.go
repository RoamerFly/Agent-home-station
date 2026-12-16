package desktop

import (
	"errors"
	"testing"
	"time"
)

func TestWindowOwnerAndReuse(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	key, err := instanceKey("bilibili")
	if err != nil {
		t.Fatal(err)
	}
	other, err := instanceKey("douyin")
	if err != nil || other == key {
		t.Fatal(other, err)
	}
	opened, activated := 0, 0
	start := func() error { opened++; return nil }
	reuse := func(name string) bool { activated++; return name == key }
	if err := singleWindow(key, func() error {
		if err := singleWindow(key, start, reuse, 0); err != nil {
			return err
		}
		if opened != 0 || activated != 1 {
			t.Fatal("reinitialized running workbench")
		}
		if err := singleWindow(key, start, func(string) bool { return false }, 0); err == nil || opened != 0 {
			t.Fatal("opened another worker before the first window was ready")
		}
		return singleWindow(other, start, reuse, 0)
	}, reuse, 0); err != nil {
		t.Fatal(err)
	}
	if err := singleWindow(key, start, reuse, 0); err != nil || opened != 2 {
		t.Fatalf("reopen: %v %d", err, opened)
	}
	failure := errors.New("startup failed")
	if err := singleWindow(key, func() error { return failure }, reuse, 0); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := singleWindow(key, start, reuse, time.Second); err != nil || opened != 3 {
		t.Fatal("failed startup retained lock")
	}
}
