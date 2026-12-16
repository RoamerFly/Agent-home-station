package douyincoord

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestSharedCommentIntent(t *testing.T) {
	const key = "AHS_SYNTHETIC_COORD_ROOT"
	const owner = "test-owner"
	if root := os.Getenv(key); root != "" {
		store := New(root)
		if os.Getenv("AHS_SYNTHETIC_PHASE") == "contend" {
			if _, err := store.Acquire(owner, "22"); !errors.Is(err, ErrBusy) {
				t.Fatal("same owner lock", err)
			}
			other, e := store.Acquire("different-owner", "11")
			if e != nil {
				t.Fatal(e)
			}
			other.Close()
			return
		}
		held, e := store.Acquire(owner, "11")
		if e != nil {
			t.Fatal(e)
		}
		if e := held.Put("123456789", State{Reply: "uncertain"}); e != nil {
			t.Fatal(e)
		}
		// Model process termination after durable intent, without closing the lease.
		os.Exit(0)
	}
	root := t.TempDir()
	store := New(root)
	child := func(phase string) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		exe, e := os.Executable()
		if e != nil {
			t.Fatal(e)
		}
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSharedCommentIntent$")
		cmd.Env = append(os.Environ(), key+"="+root, "AHS_SYNTHETIC_PHASE="+phase)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	}
	held, e := store.Acquire(owner, "11")
	if e != nil {
		t.Fatal(e)
	}
	child("contend")
	held.Close()
	child("exit")
	recovered, e := store.Acquire(owner, "11")
	if e != nil {
		t.Fatal(e)
	}
	defer recovered.Close()
	if got := recovered.Get("123456789"); got.Reply != "uncertain" || got.Version == "" {
		t.Fatal(got)
	}
	for _, pair := range [][2]string{{owner, "22"}, {"different-owner", "11"}} {
		if book, e := store.Read(pair[0], pair[1]); e != nil || len(book) != 0 {
			t.Fatal(book, e)
		}
	}
	raw, e := os.ReadFile(recovered.path)
	if e != nil || bytes.Contains(raw, []byte("123456789")) || bytes.Contains(raw, []byte("uncertain")) {
		t.Fatal("plaintext", e)
	}
	if e := os.WriteFile(recovered.path, []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := store.Read(owner, "11"); !errors.Is(e, ErrStorage) {
		t.Fatal("damaged ledger allowed writes", e)
	}
}
