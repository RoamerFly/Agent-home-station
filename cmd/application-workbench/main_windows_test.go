package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplicationToolLocation(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"bilibili", "douyin", "wechat"} {
		for _, exe := range []string{filepath.Join(dir, id+".exe"), filepath.Join(dir, "applications", id, id+".exe")} {
			if defaultToolRoot(exe) != filepath.Join(dir, "publictools") {
				t.Fatal(exe)
			}
			var out bytes.Buffer
			if err := run(id, exe, []string{"--list-tools"}, &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), `"application":"`+id+`","tools":[],"issues":[]`) {
				t.Fatal(out.String())
			}
			if err := run(id, exe, []string{"--list-tools", "--tool-root", filepath.Join(dir, "missing")}, io.Discard, io.Discard); err == nil {
				t.Fatal("explicit missing folder ignored")
			}
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("modified directory")
	}
}
