//go:build workbench_douyin

package main

import (
	"bytes"
	"io"
	"io/fs"
	"testing"
	creatorassets "wechat-bot/internal/stationui/static"
)

func TestDouyinDesktopRoutes(t *testing.T) {
	saved := openDesktop
	defer func() { openDesktop = saved }()
	calls := 0
	openDesktop = func(id string, stdio bool, _ io.Writer) error {
		if id != "douyin" || stdio != (calls == 1) {
			t.Fatal(id, stdio)
		}
		calls++
		return nil
	}
	for _, args := range [][]string{nil, {"--desktop-stdio"}} {
		if e := run("douyin", "Douyin.exe", args, io.Discard, io.Discard); e != nil {
			t.Fatal(e)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	for _, id := range []string{"bilibili", "wechat"} {
		if run(id, "other.exe", []string{"--desktop-stdio"}, io.Discard, io.Discard) == nil {
			t.Fatal("wrong app launched")
		}
	}
	js, e := fs.ReadFile(douyinDesktop{}, "assets/assistant.js")
	shared, err := fs.ReadFile(douyinAssets, "bili-ui/assistant.js")
	if e != nil || err != nil || len(js) == 0 || !bytes.Equal(js, shared) {
		t.Fatal("missing shared editor")
	}
	for _, name := range []string{"creator-workbench.html", "creator-workbench.js", "creator-workbench-account.js", "creator-workbench-player.js", "creator-workbench.css"} {
		asset := "assets/" + name
		if name == "creator-workbench.html" {
			asset = "index.html"
		}
		got, e := fs.ReadFile(douyinDesktop{}, asset)
		want, err := creatorassets.Files.ReadFile(name)
		if e != nil || err != nil || len(want) == 0 || !bytes.Equal(got, want) {
			t.Fatal(name, e, err)
		}
	}
}
