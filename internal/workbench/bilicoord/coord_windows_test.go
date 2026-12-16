package bilicoord

import (
	"errors"
	"os"
	"testing"
)

func TestAccountLockAndCrash(t *testing.T) {
	base := t.TempDir()
	const work = "BV1DEMO00001"
	acquire := func(mid string) *Lease {
		t.Helper()
		l, err := Acquire(base, mid)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	account := acquire("123")
	if _, err := Acquire(base, "123"); !errors.Is(err, ErrBusy) {
		t.Fatal("conflicting writer", err)
	}
	other := acquire("124")
	other.Close()
	if _, err := account.Reserve(work, "1", "reply", false, 0); err != nil {
		t.Fatal(err)
	}
	account.Close() // lost the response
	account = acquire("123")
	if _, err := account.Reserve(work, "1", "reply", false, 0); err == nil {
		t.Fatal("retried orphan")
	}
	unlike, err := account.Reserve(work, "1", "unlike", false, 0)
	if err != nil || unlike.Finish("accepted") != nil {
		t.Fatal(err)
	}
	if _, err = account.Reserve(work, "1", "like", true, 0); err == nil {
		t.Fatal("manual unlike restored by batch")
	}
	like, err := account.Reserve(work, "1", "like", false, 0)
	if err != nil || like.Finish("not_submitted") != nil {
		t.Fatal(err)
	}
	path := account.path
	account.Close()
	history, err := Read(base, "123")
	if err != nil || history.Get(work, "1").Like != "manual_unliked" || history.Get(work, "1").Reply != "uncertain" {
		t.Fatal(history, err)
	}
	second, err := Read(base, "124")
	if err != nil || len(second.Works) != 0 {
		t.Fatal("other account changed", err)
	}
	if err = os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Acquire(base, "123"); err == nil {
		t.Fatal("unreadable history silently reset")
	}
}
