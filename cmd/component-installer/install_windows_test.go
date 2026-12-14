package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"wechat-bot/internal/componentrefs"
)

func TestComponentNextStep(t *testing.T) {
	app := component{ID: "wechat", Kind: "application", Entrypoint: "WeChat.exe"}
	empty := componentrefs.Entry{}
	if s := app.nextStep(empty, false); !strings.Contains(s, "不继承") || !strings.Contains(s, app.Entrypoint) {
		t.Fatal(s)
	}
	if s := app.nextStep(componentrefs.Entry{Disabled: true}, false); !strings.Contains(s, "已停用") || strings.Contains(s, app.Entrypoint) {
		t.Fatal(s)
	}
	tool := component{ID: "comfyui", Kind: "tool", Requirements: []string{"本机服务"}}
	if s := tool.nextStep(componentrefs.Entry{Directory: "external"}, false); !strings.Contains(s, "已登记") || !strings.Contains(s, "本机服务") {
		t.Fatal(s)
	}
	if s := tool.nextStep(empty, true); !strings.Contains(s, "已发现") || strings.Contains(s, "已安装") {
		t.Fatal(s)
	}
}

func TestNewRootAndAddition(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	makeTool := func(id string) component {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for _, name := range []string{"plugin.json", "Tool.exe"} {
			f, err := w.Create(id + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write([]byte("fixture")); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile(id+".zip", b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return component{ID: id, Kind: "tool", Archive: id + ".zip", Folder: "publictools/" + id, Entrypoint: "Tool.exe", Bytes: int64(b.Len()), SHA256: fmt.Sprintf("%x", sha256.Sum256(b.Bytes()))}
	}
	a, b := makeTool("one"), makeTool("two")
	dest := filepath.Join(dir, "新 工作站")
	bad := b
	bad.SHA256 = "bad"
	if install(root, dest, []component{a, bad}, false) == nil {
		t.Fatal("damaged batch installed")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("partial install published")
	}
	if err := install(root, dest, []component{a}, false); err != nil {
		t.Fatal(err)
	}
	if install(root, filepath.Join(dest, "publictools"), []component{b}, true) == nil {
		t.Fatal("nested install accepted")
	}
	if err := install(root, dest, []component{b}, true); err != nil {
		t.Fatal(err)
	}
	if install(root, dest, []component{b}, true) == nil {
		t.Fatal("overwrote existing component")
	}
	for _, c := range []component{a, b} {
		if data, err := os.ReadFile(filepath.Join(dest, c.Folder, c.Entrypoint)); err != nil || string(data) != "fixture" {
			t.Fatal("installed content changed")
		}
	}
}

func TestDirectorySourceAndDuplicateIDs(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	row := component{ID: "demo", Kind: "tool", Version: "1.0.0", Folder: "publictools/demo", Entrypoint: "Tool.exe", Members: map[string]member{}}
	rev := "1234567890123456789012345678901234567890"
	doc := fmt.Sprintf(`{"id":"demo","version":"1.0.0","source_revision":"%s","host_protocol":1,"standalone":{"entrypoint":"Tool.exe"}}`, rev)
	for name, text := range map[string]string{"plugin.json": doc, "Tool.exe": "fixture", "private.txt": "synthetic"} {
		b := []byte(text)
		if err := os.WriteFile(filepath.Join(src, name), b, 0600); err != nil {
			t.Fatal(err)
		}
		if name != "private.txt" {
			row.Members[name] = member{int64(len(b)), fmt.Sprintf("%x", sha256.Sum256(b))}
		}
	}
	c := catalog{Revision: rev, Components: []component{row}}
	selected, source, err := c.selectSource(src)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	dest := filepath.Join(dir, "installed")
	if err = install(source, dest, []component{selected}, false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dest, row.Folder, "private.txt")); !os.IsNotExist(err) {
		t.Fatal("unindexed file included")
	}
	nested := filepath.Join(dest, "applications", "wrapper", "extra", "nested", "archive")
	if err = os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(dest, row.Folder), filepath.Join(nested, "renamed")); err != nil {
		t.Fatal(err)
	}
	if err = install(source, dest, []component{selected}, true); err == nil {
		t.Fatal("duplicated a misplaced and renamed component")
	}
	if err = os.WriteFile(filepath.Join(src, "Tool.exe"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = install(source, dest+"-other", []component{selected}, false); err == nil {
		t.Fatal("changed file accepted")
	}
}
