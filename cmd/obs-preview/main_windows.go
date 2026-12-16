// OBS preview uses the station's read-only capture and panel. Each request
// closes its own WebSocket. No instance stores a credential or image on disk.
package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"

	"wechat-bot/internal/obspreview"
	assets "wechat-bot/internal/stationui/static"
	"wechat-bot/internal/workbench/desktop"
)

//go:embed index.html preview.css preview.js
var files embed.FS

type panel struct{}

func (panel) Open(name string) (fs.File, error) {
	if name == "local-home.css" || name == "obs-panel.js" {
		return assets.OBSFiles.Open(name)
	}
	return files.Open(name)
}

func capture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	send := json.NewEncoder(w)
	var params struct {
		Port     int    `json:"port"`
		Password string `json:"password"`
		Inspect  bool   `json:"inspect"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	decoder.DisallowUnknownFields()
	if r.URL.Path != "/api/frame" || decoder.Decode(&params) != nil || decoder.Decode(new(any)) != io.EOF || params.Password == "" || params.Port <= 0 || params.Port > 65535 {
		w.WriteHeader(http.StatusBadRequest)
		_ = send.Encode(map[string]string{"error": "请填写本机 OBS 回环端口和密码。"})
		return
	}
	read := obspreview.Capture
	if params.Inspect {
		read = obspreview.CaptureWithStatus
	}
	frame, err := read(r.Context(), params.Port, params.Password)
	if err != nil {
		message := "读取失败，请检查本机 OBS WebSocket v5 是否已启用、端口是否正确。"
		switch {
		case errors.Is(err, obspreview.ErrAuthentication):
			message = "OBS 身份验证失败，请核对密码。"
		case errors.Is(err, obspreview.ErrInvalidFrame):
			message = "OBS 返回的节目画面无效。"
		case errors.Is(err, obspreview.ErrRequestRejected):
			message = "OBS 拒绝了当前预览请求。"
		}
		w.WriteHeader(http.StatusBadGateway)
		_ = send.Encode(map[string]string{"error": message})
		return
	}
	_ = send.Encode(frame)
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--offline-check" {
		for _, name := range []string{"index.html", "preview.css", "preview.js", "local-home.css", "obs-panel.js"} {
			data, err := fs.ReadFile(panel{}, name)
			if err != nil || len(data) == 0 {
				fmt.Fprintln(os.Stderr, "缺少预览界面资源", name)
				os.Exit(1)
			}
		}
		fmt.Println(`{"component":"obs-preview","offline":true}`)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--open" {
		if desktop.RunWindow("obs-preview", panel{}, http.HandlerFunc(capture), func() { fmt.Fprintln(os.Stdout, "obs-window-ready"); os.Stdout.Close() }) != nil {
			os.Exit(1)
		}
		return
	}
	var control io.Reader
	if len(os.Args) == 2 && os.Args[1] == "--serve" {
		control = os.Stdin
	} else if len(os.Args) != 1 {
		os.Exit(2)
	}
	if err := desktop.Run("obs-preview", panel{}, http.HandlerFunc(capture), control, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "无法启动 OBS 预览，请检查 Microsoft Edge。")
		os.Exit(1)
	}
}
