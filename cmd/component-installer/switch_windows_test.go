package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"wechat-bot/internal/componentactivity"

	"wechat-bot/internal/workspacefs"
)

func TestProgramSwitchRecoveryAndRemoval(t *testing.T) {
	dir := t.TempDir()
	base, err := workspacefs.OpenPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	c := component{ID: "audio-cpp", Kind: "tool", Folder: "publictools/audio-cpp", Entrypoint: "Tool.exe", Protocol: 1}
	active := filepath.FromSlash(c.Folder)
	if err = base.MkdirAll(active, 0700); err != nil {
		t.Fatal(err)
	}
	fixture := []byte("fixture")
	doc := fmt.Sprintf(`{"id":"audio-cpp","host_protocol":1,"version":"1.0.0","source_revision":"1234567890123456789012345678901234567890","standalone":{"entrypoint":"Tool.exe"},"release_channel":"development-preview","files":{"Tool.exe":"%x"}}`, sha256.Sum256(fixture))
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
	// A package may have valid hashes but fail to launch. Keep the
	// pre-update program and any separate data, even after both renames.
	failed := freshName()
	if err = history.Mkdir(failed, 0700); err != nil {
		t.Fatal(err)
	}
	nextBytes := []byte("synthetic invalid executable")
	nextDoc := strings.Replace(doc, fmt.Sprintf("%x", sha256.Sum256(fixture)), fmt.Sprintf("%x", sha256.Sum256(nextBytes)), 1)
	nextDoc = strings.Replace(nextDoc, "1.0.0", "1.0.1", 1)
	probe := c
	probe.verifyStart = true
	probe.Version = "1.0.1"
	probe.Members = map[string]member{}
	for name, data := range map[string][]byte{"Tool.exe": nextBytes, "plugin.json": []byte(nextDoc)} {
		probe.Members[name] = member{int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data))}
		if err = history.WriteFile(filepath.Join(failed, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	next, err := snapshotAt(history, failed, probe)
	if err != nil {
		t.Fatal(err)
	}
	if err = base.WriteFile("receipt.txt", []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	j.Active = current
	if err = j.swap(base, history, probe, transition{old, stored{failed, next}}, false); err == nil || !strings.Contains(err.Error(), "已恢复原程序") || !strings.Contains(err.Error(), "无法完成启动或样例任务") {
		t.Fatal(err)
	}
	if err = ensureMatch(base, active, c, current); err != nil {
		t.Fatal(err)
	}
	if saved, e := readJournal(history, c.ID); e != nil || saved.Pending != nil || saved.Active != current || len(saved.Backups) != 0 {
		t.Fatal(saved, e)
	}
	if b, e := base.ReadFile("receipt.txt"); e != nil || string(b) != "keep" {
		t.Fatal(e)
	}
	if err = checkInstalled(dir, probe); err == nil || !strings.Contains(err.Error(), "未启动自检") {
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
	// A later receipt belongs to data, not the program snapshot. Refuse a
	// damaged backup without clearing the recovery journal or rolling data back.
	if err = base.WriteFile("receipt.txt", []byte("later"), 0600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(old.Name, "Tool.exe")
	if err = history.WriteFile(entry, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = switchProgram(nil, dir, c, "recover"); err == nil {
		t.Fatal("restored corrupt backup")
	}
	if saved, e := readJournal(history, c.ID); e != nil || saved.Pending == nil {
		t.Fatal(saved, e)
	}
	if _, e := base.Stat(active); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if err = history.WriteFile(entry, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	if err = switchProgram(nil, dir, c, "recover"); err != nil {
		t.Fatal(err)
	}
	if err = ensureMatch(base, active, c, current); err != nil {
		t.Fatal(err)
	}
	if b, e := base.ReadFile("receipt.txt"); e != nil || string(b) != "later" {
		t.Fatal("receipt rolled back", e)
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

func TestSwitchProcessExit(t *testing.T) {
	c := component{ID: "external-tools", Kind: "tool", Folder: "publictools/external-tools", Entrypoint: "Tool.exe", Protocol: 1}
	active := filepath.FromSlash(c.Folder)
	if dir := os.Getenv("AHS_TEST_SWITCH_SANDBOX"); dir != "" {
		base, e := workspacefs.OpenPath(dir)
		if e != nil {
			t.Fatal(e)
		}
		history, e := workspacefs.EnsureDirectory(base, historyPath(c, ""))
		if e != nil {
			t.Fatal(e)
		}
		stage := func(folder, version string) snapshot {
			if e := base.MkdirAll(folder, 0700); e != nil {
				t.Fatal(e)
			}
			body := []byte("synthetic-" + version)
			doc := fmt.Sprintf(`{"id":"external-tools","host_protocol":1,"version":"%s","source_revision":"1234567890123456789012345678901234567890","standalone":{"entrypoint":"Tool.exe"},"release_channel":"development-preview","files":{"Tool.exe":"%x"}}`, version, sha256.Sum256(body))
			for name, data := range map[string][]byte{"plugin.json": []byte(doc), "Tool.exe": body} {
				if e := base.WriteFile(filepath.Join(folder, name), data, 0600); e != nil {
					t.Fatal(e)
				}
			}
			tree, e := snapshotAt(base, folder, c)
			if e != nil {
				t.Fatal(e)
			}
			return tree
		}
		old, next := freshName(), freshName()
		orig := stage(active, "1.0.0")
		j := journal{ID: c.ID, Active: orig, Pending: &transition{stored{old, orig}, stored{next, stage(historyPath(c, next), "1.0.1")}}}
		if e = j.save(history); e != nil {
			t.Fatal(e)
		}
		if os.Getenv("AHS_TEST_SWITCH_STEP") == "journal" {
			os.Exit(71)
		}
		if e = base.Rename(active, historyPath(c, old)); e != nil {
			t.Fatal(e)
		}
		if os.Getenv("AHS_TEST_SWITCH_STEP") == "backup" {
			os.Exit(71)
		}
		if e = base.Rename(historyPath(c, next), active); e != nil {
			t.Fatal(e)
		}
		os.Exit(71)
	}
	for _, step := range []string{"journal", "backup", "installed"} {
		t.Run(step, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			dir := t.TempDir()
			child := exec.Command(os.Args[0], "-test.run=^TestSwitchProcessExit$")
			child.Env = append(os.Environ(), "AHS_TEST_SWITCH_SANDBOX="+dir, "AHS_TEST_SWITCH_STEP="+step)
			if output, e := child.CombinedOutput(); e == nil || child.ProcessState == nil || child.ProcessState.ExitCode() != 71 {
				t.Fatalf("%v %s", e, output)
			}
			receipt := filepath.Join(dir, "receipt.txt")
			if e := os.WriteFile(receipt, []byte("new"), 0600); e != nil {
				t.Fatal(e)
			}
			program := filepath.Join(dir, active)
			if step == "installed" {
				if e := componentactivity.Set(program, "binding", "test", true); e != nil {
					t.Fatal(e)
				}
				if e := switchProgram(nil, dir, c, "recover"); e == nil {
					t.Fatal("replaced active program")
				}
				if e := componentactivity.Set(program, "binding", "test", false); e != nil {
					t.Fatal(e)
				}
			}
			if e := switchProgram(nil, dir, c, "recover"); e != nil {
				t.Fatal(e)
			}
			for path, want := range map[string]string{filepath.Join(program, "Tool.exe"): "synthetic-1.0.0", receipt: "new"} {
				if data, e := os.ReadFile(path); e != nil || string(data) != want {
					t.Fatal(path, e)
				}
			}
		})
	}
}
