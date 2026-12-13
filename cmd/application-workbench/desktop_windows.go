//go:build workbench_bilibili

package main

import (
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"wechat-bot/internal/workbench/assistant"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/desktop"
)

//go:embed bili-ui
var biliAssets embed.FS

func init() {
	openDesktop = func(id string, stdio bool, out io.Writer) error {
		assets, err := fs.Sub(biliAssets, "bili-ui")
		if err != nil {
			return err
		}
		base, e := os.UserCacheDir()
		if e != nil {
			return e
		}
		api := http.NewServeMux()
		assistant.New(base, id).Register(api)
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
