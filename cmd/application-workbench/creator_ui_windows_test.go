//go:build workbench_bilibili || workbench_douyin

package main

import (
	"bytes"
	"io/fs"
	"testing"

	creatorassets "wechat-bot/internal/stationui/static"
)

// Each launcher may supply its data adapter, while the visible console is shared.
func checkCreatorConsole(t *testing.T, desktop fs.FS) {
	t.Helper()
	for _, name := range []string{"creator-workbench.html", "creator-workbench.js", "creator-workbench-account.js", "creator-workbench-player.js", "creator-workbench.css"} {
		asset := "assets/" + name
		if name == "creator-workbench.html" {
			asset = "index.html"
		}
		got, e := fs.ReadFile(desktop, asset)
		want, err := creatorassets.Files.ReadFile(name)
		if e != nil || err != nil || len(want) == 0 || !bytes.Equal(got, want) {
			t.Fatal(name, e, err)
		}
	}
}
