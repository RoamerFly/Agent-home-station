package admin

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/projecttask"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/workbench/projectbridge"
)

type desktopProjectNative struct {
	fakeNative
	login string
}

func (n *desktopProjectNative) ExecutionScope(context.Context) (string, error) { return n.login, nil }

type projectTestBridge struct{ windowsBridge }

func (b projectTestBridge) verify(_ context.Context, _ string, a DesktopAI) error {
	if a.Grant != "test-grant" {
		return errStationChanged
	}
	return nil
}

func TestDesktopProjectSession(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	dir := t.TempDir()
	native := &desktopProjectNative{login: "fake-login"}
	cfg := defaults()
	cfg.PrivateEnabled = true
	cfg.Companion.Enabled = true
	cfg.AI = &DesktopAI{Source: "independent"}
	cfg.DirectIDs = []string{"owner", "other"}
	a := agentDefaults()
	a.PrivilegedThreads = []string{"*"}
	a.OwnerIDs = []string{"owner"}
	m := &Manager{native: native, dir: dir, bridge: projectTestBridge{windowsBridge{dir}}, config: cfg, agent: &agentControl{settings: a}, execution: &wechatExecution{ctx: ctx, cancel: cancel, client: native, scope: native.login}}
	defer m.Close()
	p := m.bridge.projects(m).(*desktopProjects)
	m.projects = p
	in := companion.Input{Channel: "wechat", Thread: "owner", Sender: "owner", TraceID: "trace", Account: "test", MessageTime: time.Now().Add(time.Second).Format(time.RFC3339Nano)}
	fake := desktopGrant{Chat: projectbridge.Chat{Rights: projectbridge.Rights{ID: "grant", Ops: []string{"read"}}}, Since: time.Now(), Thread: "owner", Pin: p.binding(p.policy(native.login).Pin)}
	// Exercise the same encrypted record and authorization checks even when
	// the optional built CLI is unavailable in a source-only checkout.
	saveProjectFixture(t, p, fake)
	m.config.Enabled = true
	session := p.session()
	session.SetTrace(in)
	// A saved grant without an installed program is still bound to its
	// intended conversation, but must not advertise unusable operations.
	if session.MemoryResultAuthorization() == "" {
		t.Fatal("missing trace binding")
	}
	if tools, err := session.List(ctx); err != nil || len(tools) != 0 {
		t.Fatal(tools, err)
	}
	for _, change := range []func(*companion.Input){
		func(v *companion.Input) { v.Thread = "other"; v.Sender = "other" },
		func(v *companion.Input) { v.Sender = "other" },
		func(v *companion.Input) { v.Account = "second" },
		func(v *companion.Input) { v.IsGroup = true },
		func(v *companion.Input) { v.TaskID = "job" },
		func(v *companion.Input) { v.MessageTime = time.Now().Add(-time.Hour).Format(time.RFC3339Nano) },
	} {
		bad := in
		change(&bad)
		s := p.session()
		s.SetTrace(bad)
		if tools, _ := s.List(ctx); len(tools) != 0 {
			t.Fatal("unexpected access", bad)
		}
	}
	m.config.AI.Revision = "changed"
	if session.ValidateGenerationSources(ctx) == nil {
		t.Fatal("old model still authorized")
	}
	m.config.AI.Revision = ""
	m.agent.settings.Revision++
	if session.ValidateGenerationSources(ctx) == nil {
		t.Fatal("old permission still authorized")
	}
	if e := os.Remove(p.file()); e != nil {
		t.Fatal(e)
	}
	p.tools = os.Getenv("AHS_TEST_PROJECT_TOOLS")
	docs := os.Getenv("AHS_DOCUMENT_BRIDGE_ROOT")
	if docs != "" {
		p.tools = filepath.Join(docs, "publictools")
	}
	if p.tools == "" {
		return
	}
	root := t.TempDir()
	audio := os.Getenv("AHS_TEST_AUDIO") != ""
	if audio {
		wave := make([]byte, 44+1600)
		copy(wave, "RIFF")
		copy(wave[8:], "WAVEfmt ")
		copy(wave[36:], "data")
		for at, n := range map[int]uint32{4: 1636, 16: 16, 20: 0x10001, 24: 8000, 28: 16000, 32: 0x100002, 40: 1600} {
			binary.LittleEndian.PutUint32(wave[at:], n)
		}
		if err := os.WriteFile(filepath.Join(root, "voice.wav"), wave, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, source := range []string{"independent", "station"} {
		m.config.Enabled = false
		m.config.AI = &DesktopAI{Source: source, Revision: "test-" + source}
		if source == "station" {
			m.config.AI.Grant = "test-grant"
		}
		v, e := p.action(ctx, desktopApproval{Action: "status"})
		if e != nil {
			t.Fatal(e)
		}
		view := v.(map[string]any)
		if view["warning"] != nil {
			t.Fatal(view["warning"])
		}
		q := desktopApproval{Action: "grant", Program: view["approval"].(projectbridge.Program), Directory: root, Thread: "owner", Ops: []string{"list", "read", "create", "copy_file", "copy_directory", "recursive"}, Pin: view["pin"].(string)}
		if docs != "" {
			doc, ok := view["document"].(documentbridge.Approval)
			if !ok || doc.Descriptor == "" || !doc.OCR {
				t.Fatal("document package missing")
			}
			q.Document = doc
			q.DocumentOutput = doc
			bad := q
			bad.Ops = []string{"list"}
			if _, e := p.action(ctx, bad); e == nil {
				t.Fatal("approved without read access")
			}
			bad = q
			bad.Document.Python = "unreviewed"
			if _, e := p.action(ctx, bad); e == nil {
				t.Fatal("unapproved runtime")
			}
		}
		if audio {
			a, ok := view["audio"].(portablebridge.Approval)
			if !ok || a.Descriptor == "" {
				t.Fatal("audio package missing")
			}
			q.Audio = a
			bad := q
			bad.Ops = []string{"read"}
			if _, e := p.action(ctx, bad); e == nil {
				t.Fatal("audio granted without create")
			}
		}
		if _, e = p.action(ctx, q); e != nil {
			t.Fatal(e)
		}
		status := func(active bool) {
			t.Helper()
			raw, err := p.action(ctx, desktopApproval{Action: "status"})
			if err != nil {
				t.Fatal(err)
			}
			view := raw.(map[string]any)
			if view["active"] != active || !active && view["warning"] == nil {
				t.Fatalf("incorrect project status, expected active=%v", active)
			}
		}
		status(true)
		m.config.Enabled = true
		input := in
		input.MessageTime = time.Now().Add(time.Second).Format(time.RFC3339Nano)
		var s desktopProjectAccess = m.stationConversationTools(nil, *m.config.AI)
		if source == "independent" {
			s = &permittedTools{manager: m}
		}
		s.SetTrace(input)
		if s.MemoryResultAuthorization() == "" {
			t.Fatal("no grant")
		}
		file := source + ".txt"
		raw, e := s.Call(ctx, "desktop_project_write", []byte(`{"path":"`+file+`","content":"synthetic-text"}`))
		data, readErr := os.ReadFile(filepath.Join(root, file))
		if e != nil || readErr != nil || string(data) != "synthetic-text" {
			t.Fatal(e, readErr, raw)
		}
		raw, e = s.Call(ctx, "desktop_project_read", []byte(`{"path":"`+file+`"}`))
		if e != nil || !strings.Contains(raw, "synthetic-text") {
			t.Fatal(e, raw)
		}
		type params = map[string]any
		call := func(op string, args params, want string) params {
			t.Helper()
			payload, _ := json.Marshal(args)
			reply, err := s.Call(ctx, "desktop_project_"+op, payload)
			var r params
			if err != nil || json.Unmarshal([]byte(reply), &r) != nil || r["state"] != want {
				t.Fatal(op, err, reply)
			}
			return r
		}
		info := call("read", params{"path": file, "include_sha256": true}, "completed")["result"].(params)
		copyName := source + "-copy.txt"
		part := call("copy", params{"source": file, "path": copyName, "resource_version": info["resource_version"], "expected_sha256": info["file_sha256"], "total_bytes": len(data), "page_bytes": 2}, "partial")
		if _, err := os.Stat(filepath.Join(root, copyName)); !os.IsNotExist(err) {
			t.Fatal("partial target visible")
		}
		call("copy_step", params{"task_id": part["task_id"], "action": "continue_copy", "page_bytes": len(data)}, "completed")
		folder := source + "-folder"
		if err := os.Mkdir(filepath.Join(root, folder), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, folder, file), data, 0600); err != nil {
			t.Fatal(err)
		}
		pre := call("copy_preview", params{"path": folder, "recursive": true}, "completed")["result"].(params)
		first := call("copy", params{"source": folder, "path": folder + "-copy", "directory": pre["directory"], "resource_version": pre["resource_version"], "expected_sha256": pre["expected_sha256"], "page_entries": 1}, "partial")
		call("copy_step", params{"task_id": first["task_id"], "action": "continue_copy"}, "completed")
		for _, name := range []string{copyName, filepath.Join(folder+"-copy", file)} {
			if out, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(out) != string(data) {
				t.Fatal("copy mismatch", name, err)
			}
		}
		if _, e = s.Call(ctx, "desktop_project_delete", []byte("{}")); e == nil {
			t.Fatal("delete accepted")
		}
		if audio {
			if !s.(interface{ EphemeralToolResult(string) bool }).EphemeralToolResult(privateAudioTool) {
				t.Fatal("reusable audio result")
			}
			target := source + ".wav"
			args := []byte(`{"path":"voice.wav","output":"` + target + `","start_seconds":0.05}`)
			result, e := s.Call(ctx, privateAudioTool, args)
			data, readErr := os.ReadFile(filepath.Join(root, target))
			if e != nil || readErr != nil || len(data) != 844 || !strings.Contains(result, "actual_duration_seconds") || strings.Contains(result, root) {
				t.Fatal(e, readErr, len(data), result)
			}
		}
		if docs != "" {
			if !s.(interface{ EphemeralToolResult(string) bool }).EphemeralToolResult(privateDocumentTool) {
				t.Fatal("document result reusable on retry")
			}
			filename := source + ".docx"
			makeDoc, _ := json.Marshal(map[string]string{"operation": "create", "path": file, "output": filename, "title": "Report"})
			if got, err := s.Call(ctx, privateDocumentOutputTool, makeDoc); err != nil || !strings.Contains(got, "task_id") || strings.Contains(got, "synthetic-text") {
				t.Fatal(err, got)
			}
			args, _ := json.Marshal(map[string]string{"operation": "inspect", "path": filename})
			current := p.session()
			current.SetTrace(input)
			list, err := current.List(ctx)
			found := false
			for _, tool := range list {
				if tool.Name == privateDocumentTool {
					found = true
				}
			}
			if err != nil || !found {
				t.Fatal("document tool not listed", err)
			}
			if got, err := s.Call(ctx, privateDocumentTool, args); err != nil || !strings.Contains(got, "synthetic-text") || strings.Contains(got, root) {
				t.Fatal(err, got)
			}
			for _, bad := range []companion.Input{
				{Channel: "wechat", Account: input.Account, Thread: "other", Sender: "other", TraceID: "different", MessageTime: input.MessageTime},
				{Channel: "wechat", Account: input.Account, Thread: "owner", Sender: "owner", TraceID: "history", MessageTime: input.MessageTime, HistoricalReview: true},
			} {
				other := p.session()
				other.SetTrace(bad)
				if audio {
					if _, e := other.Call(ctx, privateAudioTool, []byte(`{"path":"voice.wav","output":"unauthorized.wav"}`)); e == nil {
						t.Fatal("unauthorized audio call")
					}
				}
				if _, e := other.Call(ctx, privateDocumentTool, args); e == nil {
					t.Fatal("unauthorized document call")
				}
			}
			m.config.AI.Revision = "different-source"
			if _, e := s.Call(ctx, privateDocumentTool, args); e == nil {
				t.Fatal("stale model grant")
			}
			m.config.AI.Revision = "test-" + source
		}
		upload := params{"path": source + "-staged.txt", "content": "ab", "total_bytes": 4, "payload_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte("abcd")))}
		stage := call("write", upload, "partial")
		old := stage["task_id"].(string)
		tasks := call("staged_tasks", params{}, "completed")["tasks"].([]any)
		if len(tasks) != 1 || tasks[0].(params)["task_id"] != old {
			t.Fatal(tasks)
		}
		call("upload_step", params{"action": "append", "task_id": old, "content": "cd"}, "completed")
		upload["path"] = source + "-orphan.txt"
		orphan := call("write", upload, "partial")
		review := desktopApproval{Action: "review-staging", StagedTask: orphan["task_id"].(string)}
		if _, err := p.action(ctx, review); err == nil {
			t.Fatal("live grant cleanup")
		}
		g, e := p.load()
		if e != nil {
			t.Fatal(e)
		}
		if e = g.Access("wechat").Change("work", "", []string{"read"}, false); e != nil {
			t.Fatal(e)
		}
		status(false)
		listed, err := s.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range listed {
			if strings.HasPrefix(tool.Name, projectPrefix) {
				t.Fatal("advertised stale project access")
			}
		}
		if _, e = p.action(ctx, desktopApproval{Action: "revoke", Previous: g.ID}); e != nil {
			t.Fatal(e)
		}
		if _, err := s.Call(ctx, "desktop_project_staged_tasks", []byte("{}")); err == nil {
			t.Fatal("revoked task list")
		}
		if _, err := s.Call(ctx, "desktop_project_upload_step", []byte(`{"action":"append","task_id":"`+review.StagedTask+`","content":"cd"}`)); err == nil {
			t.Fatal("revoked append")
		}
		preview, err := p.action(ctx, review)
		if err != nil {
			t.Fatal(err)
		}
		staged := preview.(projecttask.CleanupPreview)
		if staged.Bytes != 2 || staged.Confirmation == "" {
			t.Fatal(staged)
		}
		review.Confirmation = "invalid"
		if _, err := p.action(ctx, review); err == nil {
			t.Fatal("invalid confirmation")
		}
		review.Confirmation = staged.Confirmation
		result, err := p.action(ctx, review)
		if err != nil || !result.(projecttask.CleanupPreview).Removed {
			t.Fatal(result, err)
		}
		if _, err := os.Stat(filepath.Join(root, source+"-orphan.txt")); !os.IsNotExist(err) {
			t.Fatal("published revoked file")
		}
		if saved, err := os.ReadFile(filepath.Join(root, source+"-staged.txt")); err != nil || string(saved) != "abcd" {
			t.Fatal("lost completed file")
		}
		if s.ValidateGenerationSources(ctx) == nil {
			t.Fatal("stale response")
		}
		if _, e = s.Call(ctx, "desktop_project_read", []byte("{}")); e == nil {
			t.Fatal("revoked read")
		}
		if _, e = s.Call(ctx, privateDocumentTool, []byte(`{"operation":"inspect","path":"independent.docx"}`)); e == nil {
			t.Fatal("revoked document read")
		}
	}
	rows, e := p.records()
	expected := 16
	if audio {
		expected += 2
	}
	if docs != "" {
		expected += 2
	}
	if e != nil || len(rows) != expected || !rows[expected-1].Cleared || rows[expected-1].State != "partial" || rows[expected-2].State != "completed" {
		t.Fatal(e, rows)
	}
}
func saveProjectFixture(t *testing.T, p *desktopProjects, g desktopGrant) {
	t.Helper()
	raw, e := json.Marshal(g)
	if e != nil {
		t.Fatal(e)
	}
	data, e := p.m.bridge.protect(p.file(), raw, true)
	if e != nil {
		t.Fatal(e)
	}
	if e = writePrivate(p.file(), data); e != nil {
		t.Fatal(e)
	}
}
