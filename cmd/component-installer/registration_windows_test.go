package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/workspacefs"
)

func TestRebindMovedCombination(t *testing.T) {
	dir := t.TempDir()
	old, dest := filepath.Join(dir, "原位置"), filepath.Join(dir, "新位置")
	c := catalog{Revision: strings.Repeat("1", 40)}
	makeRow := func(id, kind, folder string) component {
		t.Helper()
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		desc := "plugin.json"
		if kind == "application" {
			desc = "app.json"
		}
		row := component{ID: id, Kind: kind, Folder: groupFor(kind) + "/" + id, Version: "1.0.0", Entrypoint: "Test.exe", Members: map[string]member{}}
		manifest := fmt.Sprintf(`{"id":"%s","version":"1.0.0","source_revision":"%s","host_protocol":1,"standalone":{"entrypoint":"Test.exe"}}`, id, c.Revision)
		for name, text := range map[string]string{desc: manifest, "Test.exe": "synthetic"} {
			if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			row.Members[name] = member{int64(len(text)), fmt.Sprintf("%x", sha256.Sum256([]byte(text)))}
		}
		c.Components = append(c.Components, row)
		return row
	}
	local := makeRow("local", "application", filepath.Join(old, "applications", "local"))
	if err := manage(old, local, "disable"); err != nil {
		t.Fatal(err)
	}
	ext := filepath.Join(dir, "outside")
	internal := filepath.Join(old, "extra", "portable")
	makeRow("external", "tool", ext)
	makeRow("portable", "tool", internal)
	for _, src := range []string{ext, internal} {
		row, input, err := c.selectSource(src)
		if err != nil {
			t.Fatal(err)
		}
		err = manage(old, row, "register")
		input.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(old, dest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ext, "Test.exe"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(group string) (componentrefs.Entries, error) {
		t.Helper()
		root, err := workspacefs.OpenPath(filepath.Join(dest, group))
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		return componentrefs.Load(root)
	}
	if err := c.rebind(old+"-wrong", dest); err == nil {
		t.Fatal("wrong original location accepted")
	}
	if _, err := read("applications"); err == nil {
		t.Fatal("old binding lost")
	}
	for range 2 {
		if err := c.rebind(old, dest); err != nil {
			t.Fatal(err)
		}
	}
	apps, err := read("applications")
	if err != nil || !apps["local"].Disabled {
		t.Fatal(apps, err)
	}
	tools, err := read("publictools")
	if err != nil || !tools["external"].Disabled || tools["external"].Directory != ext || tools["portable"].Disabled || tools["portable"].Directory != filepath.Join(dest, "extra", "portable") {
		t.Fatal(tools, err)
	}
	if err = manage(dest, c.Components[1], "enable"); err == nil {
		t.Fatal("changed executable re-enabled")
	}
}
