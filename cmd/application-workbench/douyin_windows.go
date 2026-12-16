//go:build workbench_douyin

package main

import (
	"context"
	"embed"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"

	creatorassets "wechat-bot/internal/stationui/static"
	"wechat-bot/internal/workbench/assistant"
	"wechat-bot/internal/workbench/desktop"
	"wechat-bot/internal/workbench/douyindesktop"
)

//go:embed douyin-ui bili-ui/assistant.js bili-ui/chat.js
var douyinAssets embed.FS

type douyinDesktop struct{}

func (douyinDesktop) Open(name string) (fs.File, error) {
	switch name {
	case "index.html":
		return creatorassets.Files.Open("creator-workbench.html")
	case "assets/creator-workbench-entry.js":
		return douyinAssets.Open("douyin-ui/app.js")
	case "assets/douyin-review.js":
		return douyinAssets.Open("douyin-ui/review.js")
	case "assets/chat.js":
		return douyinAssets.Open("bili-ui/chat.js")
	case "assets/assistant.js":
		return douyinAssets.Open("bili-ui/assistant.js")
	case ".":
		return creatorassets.Files.Open(".")
	}
	if asset, ok := strings.CutPrefix(name, "assets/"); ok && fs.ValidPath(asset) && asset != "." {
		return creatorassets.Files.Open(asset)
	}
	return nil, fs.ErrNotExist
}

func init() {
	desktopApp = "douyin"
	openDesktop = func(id string, stdio bool, out io.Writer) error {
		base, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		lib, err := douyindesktop.New(base)
		if err != nil {
			return err
		}
		defer lib.Close()
		api := http.NewServeMux()
		drafts := assistant.New(base, id)
		drafts.ProjectTools = desktopToolRoot()
		drafts.ActiveAccount = lib.Active
		lib.BeforeChange = drafts.ChangeAccount
		lib.SavedDraft = drafts.DouyinSavedDraft
		lib.Filtered = drafts.DouyinFiltered
		lib.Responder = drafts
		drafts.ModelSaved = lib.ModelChanged
		life, cancel := context.WithCancel(context.Background())
		defer cancel()
		drafts.RegisterDouyin(life, api, lib)
		api.Handle("POST /api/douyin", lib)
		lib.RegisterMedia(api)
		lib.RegisterPublications(api)
		var in io.Reader
		if stdio {
			in = os.Stdin
		}
		return desktop.Run(id, douyinDesktop{}, api, in, out)
	}
}
