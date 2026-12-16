package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/projecttask"
)

func controlSHA(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

// Build a separate, explicitly approved test binary with deterministic
// interruption points. No environment switch or fault hook ships in Tool.exe.
func controlFixtureBuild(t *testing.T, root, dir string) string {
	t.Helper()
	pkg := filepath.Join(dir, projecttask.ID)
	if err := os.CopyFS(pkg, os.DirFS(filepath.Join(root, "publictools", projecttask.ID))); err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	marker := filepath.Join(temp, "pause")
	files := map[string]string{}
	patch := func(name, old, next string) {
		origin, err := filepath.Abs(filepath.Join("..", "projecttask", name+"_windows.go"))
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(origin)
		if err != nil || strings.Count(string(data), old) != 1 {
			t.Fatal("missing overlay site", name, err)
		}
		files[origin] = filepath.Join(temp, name+".go")
		if err = os.WriteFile(files[origin], []byte(strings.Replace(string(data), old, next, 1)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	patch("recycle", "err = commit(func() error {", "j.event(\"before_commit\")\n err = commit(func() error {")
	patch("publish", "err = commit(func() error {", "journal.event(\"before_commit\")\n err = commit(func() error {")
	patch("recovery", "if j.observe != nil {", fmt.Sprintf(`
 marker:=%q
 if data,e:=os.ReadFile(marker);e==nil && (point==string(data)||point=="purge_confirmed"&&string(data)=="pause_purge"){
  if point!="before_commit"&&string(data)!="pause_purge"{os.Exit(72)}
  if os.WriteFile(marker+".ready",[]byte("ready"),0600)!=nil{os.Exit(73)}
  for i:=0;i<6000;i++{if _,e:=os.Stat(marker);os.IsNotExist(e){return};time.Sleep(10*time.Millisecond)}
  os.Exit(74)
 }
 if j.observe != nil {`, marker))
	raw, err := os.ReadFile(filepath.Join(temp, "recovery.go"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(temp, "recovery.go"), []byte(strings.Replace(string(raw), "import (", "import (\n \"time\"", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	overlay, _ := json.Marshal(map[string]any{"Replace": files})
	spec := filepath.Join(temp, "overlay.json")
	if err = os.WriteFile(spec, overlay, 0600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(pkg, "Tool.exe")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-overlay", spec, "-o", exe, "../../cmd/project-tool")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("test build %v %s", err, data)
	}
	manifest := filepath.Join(pkg, "plugin.json")
	var p map[string]any
	data, err := os.ReadFile(manifest)
	if err != nil || json.Unmarshal(data, &p) != nil {
		t.Fatal("manifest", err)
	}
	data, err = os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	p["files"].(map[string]any)["Tool.exe"] = controlSHA(data)
	data, err = json.Marshal(p)
	if err != nil || os.WriteFile(manifest, data, 0600) != nil {
		t.Fatal("reindex", err)
	}
	return marker
}

func TestNativeProjectControlsCompatibility(t *testing.T) {
	for _, tc := range []struct {
		version            string
		writable, controls bool
	}{
		{"0.1.16", true, false}, {"0.1.17", true, true}, {"0.1.17", false, false}, {"0.2.0", true, false},
	} {
		build := projectBuild{Version: tc.version, CanWrite: tc.writable}
		if build.supportsTaskControl() != tc.controls {
			t.Fatal(tc)
		}
	}
}

func TestNativeProjectControls(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("set AHS_NATIVE_PREVIEW_ROOT to a temporary native build")
	}
	dir := t.TempDir()
	marker := controlFixtureBuild(t, root, dir)
	f := registeredCreatorFixture(t, "bilibili")
	f.handler.chat.projectTools.options.CatalogDirectory = dir
	review := func() projectReview {
		row := localProjectToolByID(t, f, projecttask.ID)
		data, _ := json.Marshal(row["native_project"])
		var v projectReview
		if json.Unmarshal(data, &v) != nil || v.Review == "" {
			t.Fatal(row)
		}
		return v
	}
	v := review()
	if code, out := f.request("PUT", nativeProjectRoute, projectDecision{Revision: v.Revision, Action: "approve", Review: v.Review, Targets: []string{"station", "bilibili"}, Writes: map[string][]string{"station": {"server_write", "server_edit"}, "bilibili": {"server_write"}}}, true); code != 200 {
		t.Fatal(code, out)
	}
	v = review()
	active := func() bool { return true }
	turn := func(trace string) *localToolSet {
		x := noticeToolSet(t, f, trace, true)
		x.bindNativeProject(active)
		return x
	}
	type args = map[string]any
	owner := func(action, id string, want int) args {
		t.Helper()
		p := args{"action": action, "caller": "station", "revision": v.Revision, "task_id": id}
		code, out := f.request("POST", projectTasksRoute, p, true)
		if code != want {
			t.Fatal(action, code, out)
		}
		return out
	}
	if code, _ := f.request("POST", projectTasksRoute, args{"action": "list", "caller": "station", "revision": v.Revision}, false); code != 403 {
		t.Fatal(code)
	}
	x := turn("cancel-live")
	grant, err := x.fileGrant(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	projects := filepath.Join(grant.Directory, "projects")
	run := func(point string) {
		if e := os.WriteFile(marker, []byte(point), 0600); e != nil {
			t.Fatal(e)
		}
	}
	run("before_commit")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan string, 1)
	go func() {
		reply, e := x.Call(ctx, nativeChangeName, json.RawMessage(`{"operation":"server_write","parameters":{"path":"cancel.txt","content":"secret-data"}}`))
		if e != nil {
			reply = e.Error()
		}
		result <- reply
	}()
	until := time.Now().Add(25 * time.Second)
	for {
		if _, e := os.Stat(marker + ".ready"); e == nil {
			break
		}
		select {
		case data := <-result:
			t.Fatal("did not pause", data)
		case <-time.After(time.Millisecond * 25):
		}
		if time.Now().After(until) {
			t.Fatal("pause timeout")
		}
	}
	list := owner("list", "", 200)
	items := list["items"].([]any)
	if len(items) != 1 || items[0].(args)["recorded"] != false {
		t.Fatal(list)
	}
	id := items[0].(args)["task_id"].(string)
	if strings.Contains(fmt.Sprint(list), "secret-data") || strings.Contains(fmt.Sprint(list), "cancel.txt") {
		t.Fatal("content in index")
	}
	if status := owner("status", id, 200); status["state"] != "in_progress_or_unknown" {
		t.Fatal(status)
	}
	bili := creatorDirectoryTools(t, f, "bilibili", "control-other")
	bili.bindNativeProject(active)
	denyDirectoryCall(t, bili, nativeTaskName, args{"action": "cancel", "task_id": id})
	if code, _ := f.request("POST", projectTasksRoute, args{"caller": "bilibili", "revision": v.Revision, "action": "cancel", "task_id": id}, true); code != 409 {
		t.Fatal("cross-scope cancel", code)
	}
	if r := owner("cancel", id, 200); r["cancel_requested"] != true || r["state"] == "cancelled" {
		t.Fatal("premature cancellation", r)
	}
	if err = os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-result:
		if !strings.Contains(got, `"state":"cancelled"`) {
			t.Fatal(got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("cancel timeout")
	}
	if _, e := os.Stat(filepath.Join(projects, "cancel.txt")); !os.IsNotExist(e) {
		t.Fatal("cancel published")
	}
	if r := owner("cancel", id, 200); r["state"] != "cancelled" {
		t.Fatal(r)
	}
	for _, point := range []string{"original_moved", "output_published", "conflict"} {
		t.Log(point)
		name := point + ".txt"
		file := filepath.Join(projects, name)
		original := []byte("original")
		if err := os.WriteFile(file, original, 0600); err != nil {
			t.Fatal(err)
		}
		tool := turn(point)
		if point == "conflict" {
			run("original_moved")
		} else {
			run(point)
		}
		denyDirectoryCall(t, tool, nativeChangeName, args{"operation": "server_edit", "parameters": args{"path": name, "content": "edited", "expected_sha256": controlSHA(original)}})
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		task := tool.run.Operations[0].Target
		if r := owner("status", task, 200); r["state"] != "in_progress_or_unknown" {
			t.Fatal(r)
		}
		if point == "conflict" {
			if e := os.WriteFile(file, []byte("other"), 0600); e != nil {
				t.Fatal(e)
			}
		}
		if point == "original_moved" {
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatal("status changed target")
			}
			f = localRestartChat(t, f)
			f.handler.chat.projectTools.options.CatalogDirectory = dir
		}
		check := turn("review-" + point)
		control := args{"action": "recover", "task_id": task}
		denyDirectoryCall(t, tool, nativeTaskName, control)
		if point == "original_moved" {
			revoked := turn("revoked-at-recovery")
			checks := 0
			revoked.modelGuard = func(ctx context.Context) error {
				checks++
				if checks >= 2 {
					return errDirectoryDenied
				}
				return ctx.Err()
			}
			denyDirectoryCall(t, revoked, nativeTaskName, control)
			if _, err := os.Stat(file); checks < 2 || !os.IsNotExist(err) {
				t.Fatal("revocation must leave pending original untouched", checks, err)
			}
		}
		got := localWorkspaceToolCall(t, check, nativeTaskName, control)
		want, state := "original", "not_published"
		if point == "output_published" {
			want, state = "edited", "completed"
		}
		if point == "conflict" {
			want, state = "other", "in_progress_or_unknown"
		}
		data, e := os.ReadFile(file)
		if !strings.Contains(got, state) || e != nil || string(data) != want {
			t.Fatalf("recover %s %s %v", got, data, e)
		}
		repeat := owner("recover", task, 200)
		if !strings.Contains(fmt.Sprint(repeat), state) {
			t.Fatal("repeated recovery", repeat)
		}
		left, _ := filepath.Glob(filepath.Join(projects, ".ahs-pending-*"))
		if point == "conflict" && len(left) < 2 || point != "conflict" && len(left) != 0 {
			t.Fatal("unexpected evidence", left)
		}
	}
	code, first := f.request("POST", projectTasksRoute, args{"caller": "station", "action": "list", "revision": v.Revision, "limit": 1}, true)
	if code != 200 || first["next_cursor"] == "" {
		t.Fatal(code, first)
	}
	code, next := f.request("POST", projectTasksRoute, args{"caller": "station", "action": "list", "revision": v.Revision, "limit": 7, "cursor": first["next_cursor"]}, true)
	if code != 200 || len(next["items"].([]any)) != 3 {
		t.Fatal(code, next)
	}
	store, in, err := f.handler.chat.conversation()
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Clear(companion.ScopeID(in.Channel, in.Account, in.Thread)); err != nil {
		t.Fatal(err)
	}
	if page := owner("list", "", 200); len(page["items"].([]any)) != 0 {
		t.Fatal("forgotten task leaked", page)
	}
	owner("recover", id, 409)
	denyDirectoryCall(t, turn("after-clear"), nativeTaskName, args{"action": "cancel", "task_id": id})
	if code, _ = f.request("PUT", nativeProjectRoute, projectDecision{Revision: v.Revision, Action: "disable"}, true); code != 200 {
		t.Fatal(code)
	}
	owner("list", "", 409)
	owner("cancel", id, 409)
}
