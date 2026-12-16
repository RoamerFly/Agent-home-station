package projecttask

import (
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/hostfile"
)

func TestRunCopyOwnerCleanup(t *testing.T) {
	spool := t.TempDir()
	id := sumJSON("task")
	path, e := os.MkdirTemp(spool, "work-")
	if e != nil {
		t.Fatal(e)
	}
	key, e := rootIdentity(path)
	if e != nil {
		t.Fatal(e)
	}
	marker := runCopy{ID: id, Name: filepath.Base(path), Identity: key}
	if e = marker.save(spool, "scope"); e != nil {
		t.Fatal(e)
	}
	review := func(owner, token string, allow bool) (RetiredTask, error) {
		var view RetiredTask
		e := reviewRun(t.Context(), spool, id, "scope", owner, token, func() bool { return allow }, &view)
		return view, e
	}
	for _, suffix := range []string{".lock", ".broker"} {
		unlock, e := hostfile.TryLock(filepath.Join(spool, id+suffix))
		if e != nil {
			t.Fatal(e)
		}
		view, e := review("owner", "", true)
		unlock()
		if e != nil || view.Run == nil || view.Run.Status != "busy" || view.Cleanup != nil {
			t.Fatal("live", view, e)
		}
	}
	view, e := review("owner", "", true)
	if e != nil || view.Run == nil || view.Run.Status != "unknown" || view.Cleanup == nil || view.Cleanup.Confirmation == "" {
		t.Fatal("preview", view, e)
	}
	token := view.Cleanup.Confirmation
	if _, e = review("other", token, true); e == nil {
		t.Fatal("session changed")
	}
	if _, e = review("owner", token, false); e == nil {
		t.Fatal("authority changed")
	}
	if e = os.Rename(path, path+"-prior"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = review("owner", token, true); e == nil {
		t.Fatal("replacement accepted")
	}
	if e = os.Rename(path, path+"-unrelated"); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path+"-prior", path); e != nil {
		t.Fatal(e)
	}
	view, e = review("owner", token, true)
	if e != nil || view.Cleanup == nil || !view.Cleanup.Removed {
		t.Fatal(view, e)
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("retained")
	}
	if _, e = os.Stat(path + "-unrelated"); e != nil {
		t.Fatal(e)
	}
	if _, e = review("owner", token, true); e == nil {
		t.Fatal("confirmation replay")
	}
}
