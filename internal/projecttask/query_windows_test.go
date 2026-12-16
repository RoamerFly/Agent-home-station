package projecttask

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/tooltask"
)

func selectWorkspace(t *testing.T) (Access, string) {
	t.Helper()
	parent := t.TempDir()
	root := filepath.Join(parent, "我的 项目")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	owner := Access{State: filepath.Join(parent, "私有"), Caller: "local-owner"}
	if err := owner.Change("work", root, []string{"list", "read"}, false); err != nil {
		t.Fatal(err)
	}
	return owner, root
}
func request(a Access, op string, p any) tooltask.Request {
	raw, _ := json.Marshal(p)
	r := tooltask.Request{Protocol: 1, Tool: ID, Caller: a.Caller, TaskID: "q1", Operation: op, Action: "query", Parameters: raw}
	if op != "server_status" {
		r.Resources = []string{"work"}
	}
	return r
}
func query(t *testing.T, a Access, op string, p any, want string) QueryReply {
	t.Helper()
	r := a.Query(t.Context(), request(a, op, p))
	if r.State != want && !(r.State == "rejected" && r.ErrorCode == want) {
		t.Fatalf("%s wanted %s got %+v", op, want, r)
	}
	if r.State == "rejected" && (r.Result != nil || r.Authorization != "" || r.Continuation != nil) {
		t.Fatal("data in rejection")
	}
	return r
}
func writeSample(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceDelegationAndCursors(t *testing.T) {
	owner, root := selectWorkspace(t)
	writeSample(t, filepath.Join(root, "a.txt"), []byte("visible"))
	writeSample(t, filepath.Join(root, "b.txt"), []byte("other"))
	if err := owner.Change("aux", t.TempDir(), []string{"list"}, false); err != nil {
		t.Fatal(err)
	}
	first := query(t, owner, "server_status", map[string]int{"limit": 1}, "partial")
	last := query(t, owner, "server_status", first.Continuation, "completed")
	if last.Result.(agenthost.DirectoryPage).Directories[0].ID != "work" {
		t.Fatal(last)
	}
	app := Access{State: owner.State, Caller: "wechat", Session: "team"}
	if err := app.Change("work", "", []string{"list"}, false); err != nil {
		t.Fatal(err)
	}
	query(t, owner, "server_status", first.Continuation, "resource_changed")
	listing := query(t, app, "server_list", map[string]int{"limit": 1}, "partial")
	query(t, app, "server_list", listing.Continuation, "completed")
	query(t, owner, "server_list", listing.Continuation, "resource_changed")
	writeSample(t, filepath.Join(root, "c.txt"), []byte("third"))
	query(t, app, "server_list", listing.Continuation, "resource_changed")
	read := map[string]string{"path": "a.txt"}
	query(t, app, "server_read", read, "access_denied")
	for _, other := range []Access{{owner.State, "wechat", "other"}, {owner.State, "douyin", "team"}} {
		q := query(t, other, "server_status", map[string]int{}, "completed")
		if q.Result.(agenthost.DirectoryPage).Total != 0 {
			t.Fatal("leaked root")
		}
		query(t, other, "server_list", map[string]int{}, "access_denied")
	}
	if err := app.Change("work", "", []string{"read"}, false); err != nil {
		t.Fatal(err)
	}
	query(t, app, "server_read", read, "completed")
	query(t, app, "server_list", map[string]int{}, "access_denied")
	if err := owner.Change("work", root, []string{"list"}, false); err != nil {
		t.Fatal(err)
	}
	query(t, app, "server_read", read, "access_denied")
	if err := app.Change("work", "", []string{"read"}, false); err == nil {
		t.Fatal("delegation exceeded owner")
	}
	if err := owner.Change("work", root, []string{"read", "list"}, false); err != nil {
		t.Fatal(err)
	}
	query(t, app, "server_read", read, "access_denied")
}

func TestWorkspaceBinaryTextAndRevoke(t *testing.T) {
	owner, root := selectWorkspace(t)
	data := bytes.Repeat([]byte{0, 255, 1}, 800000)
	writeSample(t, filepath.Join(root, "原件.bin"), data)
	first := query(t, owner, "server_read", map[string]any{"path": "原件.bin", "page_bytes": 1200001}, "partial")
	second := query(t, owner, "server_read", first.Continuation, "completed")
	var collected []byte
	for _, reply := range []QueryReply{first, second} {
		part, err := base64.StdEncoding.DecodeString(reply.Result.(map[string]any)["content"].(string))
		if err != nil {
			t.Fatal(err)
		}
		collected = append(collected, part...)
	}
	if !bytes.Equal(data, collected) {
		t.Fatal("binary page mismatch")
	}
	writeSample(t, filepath.Join(root, "中文.txt"), []byte("第一行内容"))
	page := query(t, owner, "server_read", map[string]any{"path": "中文.txt", "encoding": "utf8", "page_bytes": 5}, "partial")
	if page.Result.(map[string]any)["content"] != "第" {
		t.Fatal(page)
	}
	next := query(t, owner, "server_read", page.Continuation, "partial")
	if next.Result.(map[string]any)["content"] != "一" {
		t.Fatal(next)
	}
	w, err := owner.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, out, _, err := w.query(t.Context(), request(owner, "server_read", map[string]any{"path": "原件.bin", "page_bytes": 2000000}), func() error {
		calls++
		if calls == 2 {
			if err := owner.Change("work", "", nil, true); err != nil {
				t.Fatal(err)
			}
		}
		return owner.checkRevision(t.Context(), w.revision)
	})
	if !errors.Is(err, tooltask.ErrChanged) || out != nil || calls != 2 {
		t.Fatal("revoked read", err, calls)
	}
	query(t, owner, "server_read", first.Continuation, "access_denied")
	if err := owner.Change("work", root, []string{"read"}, false); err != nil {
		t.Fatal(err)
	}
	query(t, owner, "server_read", first.Continuation, "resource_changed")
	pinned := owner.QueryAt(t.Context(), request(owner, "server_read", map[string]string{"path": "原件.bin"}), first.Authorization)
	if pinned.ErrorCode != "resource_changed" || pinned.Result != nil {
		t.Fatal("accepted stale authorization")
	}
	path := filepath.Join(root, "中文.txt")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	current := query(t, owner, "server_read", map[string]any{"path": "中文.txt", "page_bytes": 6}, "partial")
	writeSample(t, path, []byte("新一行内容"))
	if err = os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	query(t, owner, "server_read", current.Continuation, "resource_changed")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if q := owner.Query(ctx, request(owner, "server_read", map[string]string{"path": "中文.txt"})); q.ErrorCode != "interrupted" || q.Result != nil {
		t.Fatal("cancelled read", q)
	}
}

func TestWorkspacePrivateAndLinkedPaths(t *testing.T) {
	owner, root := selectWorkspace(t)
	for _, bad := range []string{owner.State, filepath.Dir(owner.State), filepath.Join(owner.State, "inner"), root} {
		if err := owner.Change("other", bad, []string{"read"}, false); err == nil {
			t.Fatal("overlapping root", bad)
		}
	}
	writeSample(t, filepath.Join(root, ".env"), []byte("synthetic"))
	writeSample(t, filepath.Join(root, "provider-key"), []byte("synthetic"))
	writeSample(t, filepath.Join(owner.State, "outside.txt"), []byte("private"))
	if err := os.Link(filepath.Join(owner.State, "outside.txt"), filepath.Join(root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(root, "mount"), owner.State)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, bad := range []string{"../私有/" + grantFile, "mount/" + grantFile, "mount/outside.txt", "alias.txt", "provider-key", ".env", ".ENV.", ".env:stream", filepath.Join(root, "plain.txt"), "dir/../plain.txt", `dir\file`, "NUL"} {
		query(t, owner, "server_read", map[string]string{"path": bad}, "access_denied")
	}
	query(t, owner, "server_list", map[string]string{"path": "mount"}, "access_denied")
	query(t, owner, "server_read", map[string]string{"path": "missing.txt"}, "not_found")
	query(t, owner, "server_read", map[string]string{"path": "missing.txt", "allow": "read"}, "invalid_request")
	result := query(t, owner, "server_list", map[string]int{}, "completed")
	if result.Result.(map[string]any)["total"] != 0 {
		t.Fatal("private entry exposed", result)
	}
	if err := os.Rename(root, root+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	query(t, owner, "server_list", map[string]int{}, "access_denied")
	wire, _ := json.Marshal(query(t, owner, "server_status", map[string]int{}, "completed"))
	if strings.Contains(string(wire), "work\"") || bytes.Contains(wire, []byte("我的 项目")) {
		t.Fatal("root replacement")
	}
}
