//go:build workbench_bilibili

package main

import (
	"context"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"

	creatorassets "wechat-bot/internal/stationui/static"
	"wechat-bot/internal/workbench/assistant"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/bilidesktop"
	"wechat-bot/internal/workbench/desktop"
)

//go:embed bili-ui
var biliAssets embed.FS

// Use the station's page and renderers. Only the data adapter differs.
type creatorDesktop struct{}

func (creatorDesktop) Open(name string) (fs.File, error) {
	switch name {
	case "index.html":
		return creatorassets.Files.Open("creator-workbench.html")
	case "assets/creator-workbench-entry.js":
		return biliAssets.Open("bili-ui/app.js")
	case "assets/understanding.js":
		return biliAssets.Open("bili-ui/understanding.js")
	case "assets/chat.js":
		return biliAssets.Open("bili-ui/chat.js")
	case "assets/assistant.js":
		return biliAssets.Open("bili-ui/assistant.js")
	case ".":
		return creatorassets.Files.Open(".")
	}
	if asset, ok := strings.CutPrefix(name, "assets/"); ok && fs.ValidPath(asset) && asset != "." {
		return creatorassets.Files.Open(asset)
	}
	return nil, fs.ErrNotExist
}

func init() {
	desktopApp = "bilibili"
	openDesktop = func(id string, stdio bool, out io.Writer) error {
		assets := creatorDesktop{}
		base, e := os.UserCacheDir()
		if e != nil {
			return e
		}
		api := http.NewServeMux()
		drafts := assistant.New(base, id)
		drafts.ProjectTools = desktopToolRoot()
		library := bilidesktop.New(base, drafts.ChangeAccount)
		defer library.Close()
		drafts.ActiveAccount = library.Active
		library.ApplyLikes = drafts.ApplyLikes
		drafts.Register(api)
		lifetime, cancel := context.WithCancel(context.Background())
		defer cancel()
		drafts.RegisterReview(lifetime, api, library)
		library.RegisterCleanup(lifetime, api)
		library.RegisterPublications(api)
		api.Handle("POST /api/library", library)
		api.HandleFunc("GET "+bilidesktop.MediaPath+"{key}/{id}/{kind}", library.Media)
		api.HandleFunc("POST /api/comments", commentPage)
		var input io.Reader
		if stdio {
			input = os.Stdin
		}
		return desktop.Run(id, assets, api, input, out)
	}
}

func commentPage(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	page, _ := strconv.Atoi(params.Get("page"))
	size, _ := strconv.Atoi(params.Get("size"))
	q := bilibili.Query{Root: params.Get("root"), Sort: params.Get("sort"), Page: page, PageSize: size}
	if err := q.Validate(); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	data, err := bilibili.ReadPage(r.Body, q)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}
