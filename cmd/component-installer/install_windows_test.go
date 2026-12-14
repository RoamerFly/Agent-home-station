package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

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
