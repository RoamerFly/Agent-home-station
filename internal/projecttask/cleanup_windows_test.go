package projecttask

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"wechat-bot/internal/hostfile"
)

func TestCleanupAfterRevoke(t *testing.T) {
	owner, root := setupChanges(t)
	a := Access{owner.State, "wechat", "example"}
	if e := a.Change("work", "", []string{"create"}, false); e != nil {
		t.Fatal(e)
	}
	body := []byte("private content")
	u := transfer("demo", body)
	r := runChange(t, a, uploadRequest(a, "one", "server_write", "out", "", u, body[:5]), "partial")
	folder, _ := a.uploadFolder(u.ID)
	file := filepath.Join(folder, "payload")
	lock, e := hostfile.Lock(filepath.Join(folder, "transfer.lock"))
	if e != nil {
		t.Fatal(e)
	}
	_, err := a.CleanupUpload(t.Context(), u.ID, "")
	lock()
	if err == nil {
		t.Fatal("active upload eligible")
	}
	view, e := a.CleanupUpload(t.Context(), u.ID, "")
	if e != nil || view.Removed || view.Confirmation == "" || view.Bytes != 5 {
		t.Fatal(view, e)
	}
	next := nextUpload(t, r, body[:5])
	runChange(t, a, uploadRequest(a, "two", "server_write", "out", "", next, body[5:8]), "partial")
	if e = a.Change("work", "", nil, true); e != nil {
		t.Fatal(e)
	}
	if _, e = a.CleanupUpload(t.Context(), u.ID, view.Confirmation); e == nil {
		t.Fatal("stale preview")
	}
	if data, e := os.ReadFile(file); e != nil || !bytes.Equal(data, body[:8]) {
		t.Fatal("wrong remaining bytes", e)
	}
	if _, e = owner.CleanupUpload(t.Context(), u.ID, ""); e == nil {
		t.Fatal("mixed scopes")
	}
	view, e = a.CleanupUpload(t.Context(), u.ID, "")
	if e != nil || view.Bytes != 8 {
		t.Fatal(view, e)
	}
	out, e := a.CleanupUpload(t.Context(), u.ID, view.Confirmation)
	if e != nil || !out.Removed || out.Bytes != 8 {
		t.Fatal(out, e)
	}
	if _, e = os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("payload left")
	}
	if _, e = os.Stat(filepath.Join(root, "out")); !os.IsNotExist(e) {
		t.Fatal("touched project")
	}
}

func TestCleanupPreservesRecoveryEvidence(t *testing.T) {
	a, file, control := crashDuringPublish(t, "upload", "original_moved")
	if _, e := a.CleanupUpload(t.Context(), "publish", ""); e == nil {
		t.Fatal("sealed transfer was eligible")
	}
	runChange(t, a, control, "not_published")
	if data, e := os.ReadFile(file); e != nil || string(data) != "original" {
		t.Fatal("lost original", e)
	}
	if _, e := a.CleanupUpload(t.Context(), "publish", ""); e != nil {
		t.Fatal(e)
	}
}
