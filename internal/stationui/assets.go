// Package stationui owns the small, application-independent desktop home.
//
// Keeping these assets out of admin lets agent-home-station embed only its own
// first-run UI. The legacy management console continues to expose the old
// /local-home compatibility route through the same files.
package stationui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
	"strings"
	creatorassets "wechat-bot/internal/stationui/static"

	"wechat-bot/internal/wechatui"
)

//go:embed static/local-home.* static/obs-panel.js static/creator-workbench-entry.js static/night-sea.webp static/tide-atlas.webp static/whale-girl-cutout.png
var files embed.FS

// Only the station entry script is host-specific. The desktop applications
// supply their own entry scripts and share this exact set of page resources.
func readAsset(name string) ([]byte, error) {
	if name != "creator-workbench-entry.js" && (strings.HasPrefix(name, "creator-workbench") || strings.HasPrefix(name, "publication-review.") || name == "whale-girl-cutout.webp") {
		return creatorassets.Files.ReadFile(name)
	}
	return files.ReadFile("static/" + name)
}

type asset struct {
	file        string
	contentType string
}

var routes = map[string]asset{
	"/assets/obs-panel.js":                    {file: "obs-panel.js", contentType: "application/javascript; charset=utf-8"},
	"/assets/publication-review.js":           {file: "publication-review.js", contentType: "application/javascript; charset=utf-8"},
	"/assets/publication-review.css":          {file: "publication-review.css", contentType: "text/css; charset=utf-8"},
	"/assets/creator-workbench-generation.js": {file: "creator-workbench-generation.js", contentType: "application/javascript; charset=utf-8"},
	"/assets/creator-workbench-cleanup.js":    {file: "creator-workbench-cleanup.js", contentType: "application/javascript; charset=utf-8"},
	"/workbench/douyin":                       {file: "creator-workbench.html", contentType: "text/html; charset=utf-8"},
	"/workbench/bilibili":                     {file: "creator-workbench.html", contentType: "text/html; charset=utf-8"},
	"/assets/creator-workbench-entry.js":      {file: "creator-workbench-entry.js", contentType: "application/javascript; charset=utf-8"},
	"/assets/creator-workbench-account.js":    {file: "creator-workbench-account.js", contentType: "application/javascript; charset=utf-8"},
	"/assets/creator-workbench-player.js":     {file: "creator-workbench-player.js", contentType: "application/javascript; charset=utf-8"},
	"/assets/creator-workbench.js":            {file: "creator-workbench.js", contentType: "application/javascript; charset=utf-8"},
	"/assets/creator-workbench.css":           {file: "creator-workbench.css", contentType: "text/css; charset=utf-8"},
	"/assets/bilibili-workbench.js":           {file: "bilibili-workbench.js", contentType: "application/javascript; charset=utf-8"},
	"/":                                       {file: "local-home.html", contentType: "text/html; charset=utf-8"},
	"/assets/local-home.js":                   {file: "local-home.js", contentType: "application/javascript; charset=utf-8"},
	"/assets/local-home.css":                  {file: "local-home.css", contentType: "text/css; charset=utf-8"},
	// The station shell uses the smaller WebP; the PNG stays as the legacy
	// console's fallback because that page still links to it.
	"/assets/whale-girl-cutout.webp": {file: "whale-girl-cutout.webp", contentType: "image/webp"},
	"/assets/whale-girl-cutout.png":  {file: "whale-girl-cutout.png", contentType: "image/png"},
	"/assets/night-sea.webp":         {file: "night-sea.webp", contentType: "image/webp"},
	"/assets/tide-atlas.webp":        {file: "tide-atlas.webp", contentType: "image/webp"},
}

const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: https://archive.biliimg.com https://ua.hdslb.com; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// Register mounts the station's public shell. It intentionally includes only
// static assets; all state-changing station endpoints remain in the host.
func Register(mux *http.ServeMux) {
	wechatui.Register(mux)
	for route := range routes {
		mux.HandleFunc("GET "+route, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != route || !serve(w, r, route) {
				http.NotFound(w, r)
			}
		})
	}
}

// ServeLegacy writes a station page or asset for a legacy compatibility route. It
// reports false when path is not part of the station UI, so callers can keep
// their own routing and 404 behavior.
func ServeLegacy(w http.ResponseWriter, r *http.Request, path string) bool {
	switch path {
	case "/":
		return false
	case "/local-home":
		path = "/"
	}
	return serve(w, r, path)
}

// assetDigests is computed once because the embedded files never change while
// the process runs. It lets the browser revalidate instead of refetching the
// whole shell on every window reload.
var assetDigests = func() map[string]string {
	digests := make(map[string]string, len(routes))
	for route, entry := range routes {
		data, err := readAsset(entry.file)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		digests[route] = `"` + hex.EncodeToString(sum[:12]) + `"`
	}
	return digests
}()

func serve(w http.ResponseWriter, r *http.Request, path string) bool {
	if path == "/" && r != nil {
		switch app := r.URL.Query().Get("workbench"); app {
		case "douyin", "bilibili":
			path = "/workbench/" + app
		}
	}
	entry, ok := routes[path]
	if !ok {
		return false
	}
	data, err := readAsset(entry.file)
	if err != nil {
		return false
	}
	etag := assetDigests[path]
	w.Header().Set("Content-Type", entry.contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
	if entry.contentType != "text/html; charset=utf-8" {
		// Assets are revalidated with a strong ETag instead of being forbidden
		// from the cache; the HTML shell keeps no-store so an update is picked
		// up on the next reload.
		w.Header().Set("Cache-Control", "no-cache")
		if etag != "" {
			w.Header().Set("ETag", etag)
			if r != nil && r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return true
			}
		}
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	_, _ = w.Write(data)
	return true
}
