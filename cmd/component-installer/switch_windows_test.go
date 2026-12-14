package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/workspacefs"
)

func TestProgramSwitchRecoveryAndRemoval(t *testing.T) {
	dir := t.TempDir()
	base, err := workspacefs.OpenPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	c := component{ID: "demo", Kind: "tool", Folder: "publictools/demo", Entrypoint: "Tool.exe", Protocol: 1}
	active := filepath.FromSlash(c.Folder)
	if err = base.MkdirAll(active, 0700); err != nil {
		t.Fatal(err)
	}
	fixture := []byte("fixture")
	doc := fmt.Sprintf(`{"id":"demo","host_protocol":1,"version":"1.0.0","source_revision":"1234567890123456789012345678901234567890","standalone":{"entrypoint":"Tool.exe"},"release_channel":"development-preview","files":{"Tool.exe":"%x"}}`, sha256.Sum256(fixture))
	for name, data := range map[string][]byte{"plugin.json": []byte(doc), "Tool.exe": fixture} {
		if err = base.WriteFile(filepath.Join(active, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	current, err := snapshotAt(base, active, c)
	if err != nil {
		t.Fatal(err)
	}
	history, err := workspacefs.EnsureDirectory(base, historyPath(c, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	old := stored{freshName(), current}
	missing := stored{freshName(), current}
	// Simulate a failed second rename; the old version must return immediately.
	j := journal{ID: c.ID}
	if j.swap(base, history, c, transition{old, missing}, false) == nil {
		t.Fatal("missing incoming version accepted")
	}
	if err = ensureMatch(base, active, c, current); err != nil {
		t.Fatal(err)
	}
	// Simulate interruption between the two renames with only the journal durable.
	j.Pending = &transition{old, missing}
	if err = j.save(history); err != nil {
		t.Fatal(err)
	}
	if err = base.Rename(active, historyPath(c, old.Name)); err != nil {
		t.Fatal(err)
	}
	if err = switchProgram(nil, dir, c, "recover"); err != nil {
		t.Fatal(err)
	}
	if err = ensureMatch(base, active, c, current); err != nil {
		t.Fatal(err)
	}
	if err = switchProgram(nil, dir, c, "remove"); err != nil {
		t.Fatal(err)
	}
	if _, err = base.Lstat(active); !os.IsNotExist(err) {
		t.Fatal("removed program still in discovery path")
	}
	// An owner may link another copy while the old local version is removed.
	external := filepath.Join(t.TempDir(), "external")
	if err = os.Mkdir(external, 0700); err != nil {
		t.Fatal(err)
	}
	content := []byte(doc)
	ex := c
	ex.Members = map[string]member{}
	for file, b := range map[string][]byte{"plugin.json": content, "Tool.exe": fixture} {
		if err = os.WriteFile(filepath.Join(external, file), b, 0600); err != nil {
			t.Fatal(err)
		}
		ex.Members[file] = member{int64(len(b)), fmt.Sprintf("%x", sha256.Sum256(b))}
	}
	ex.input, err = workspacefs.OpenPath(external)
	if err != nil {
		t.Fatal(err)
	}
	defer ex.input.Close()
	if err = manage(dir, ex, "register"); err != nil {
		t.Fatal(err)
	}
	if err = switchProgram(nil, dir, c, "restore"); err == nil {
		t.Fatal("restored over an external registration")
	}
	if err = manage(dir, ex, "unregister"); err != nil {
		t.Fatal(err)
	}
	if err = switchProgram(nil, dir, c, "restore"); err != nil {
		t.Fatal(err)
	}
	if err = base.WriteFile(filepath.Join(active, "personal.txt"), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	if err = switchProgram(nil, dir, c, "remove"); err == nil {
		t.Fatal("moved personal files")
	}
	if _, err = base.Lstat(filepath.Join(active, "personal.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestRequiredDependencyBlocksRemoval(t *testing.T) {
	for _, raw := range []string{`"demo"`, `{"id":"demo","version":"^1.0.0"}`} {
		row := found{declaration: declaration{ID: "app", Required: []json.RawMessage{json.RawMessage(raw)}}}
		if checkDependents([]found{row}, "demo") == nil {
			t.Fatal("required component removable")
		}
	}
}
