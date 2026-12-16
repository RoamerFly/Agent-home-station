// Package comfytest provides an offline loopback backend for CLI integration tests.
package comfytest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

type Server struct {
	Directory      string
	Port           uint16
	Posts, Cancels atomic.Int32
}

func Start(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	graph := []byte(`{"1":{"class_type":"EmptyImage","inputs":{"width":64,"height":64,"batch_size":1,"color":0}},"9":{"class_type":"SaveImage","inputs":{"images":["1",0],"filename_prefix":"test"}}}`)
	reg := fmt.Sprintf(`{"schema_version":1,"comfyui_version":"0.37.2","workflows":[{"id":"sample","label":"Sample","graph":"sample.json","save_node":"9","sha256":"%x","parameters":[{"id":"width","label":"Width","kind":"integer","minimum":16,"maximum":256,"node":"1","input":"width","required":true}]}]}`, sha256.Sum256(graph))
	for name, b := range map[string][]byte{"sample.json": graph, "registry.json": []byte(reg)} {
		if e := os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}

	srv := &Server{Directory: dir}
	var prompt atomic.Value

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := prompt.Load().(string)
		switch r.Method + " " + r.URL.Path {
		case "GET /system_stats":
			fmt.Fprint(w, `{"system":{"comfyui_version":"0.37.2"}}`)
		case "POST /prompt":
			var p struct {
				ID string `json:"prompt_id"`
			}
			if json.NewDecoder(r.Body).Decode(&p) != nil || p.ID == "" {
				t.Error("missing prompt id")
			}
			srv.Posts.Add(1)
			prompt.Store(p.ID)
			fmt.Fprintf(w, `{"prompt_id":%q}`, p.ID)
		case "GET /api/jobs/" + id:
			fmt.Fprintf(w, `{"id":%q,"status":"in_progress"}`, id)
		case "GET /history/" + id:
			fmt.Fprintf(w, `{%q:{"status":{"status_str":"success","completed":true},"outputs":{"9":{"images":[{"filename":"image_00001_.png","subfolder":%q,"type":"output"}]}}}}`, id, "station-"+id)
		case "POST /api/jobs/" + id + "/cancel":
			srv.Cancels.Add(1)
			fmt.Fprint(w, `{"cancelled":false}`)
		case "GET /view":
			w.Header().Set("Content-Type", "image/png")
			_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 96, 64)))
		default:
			http.NotFound(w, r)
		}
	}))

	t.Cleanup(backend.Close)
	srv.Port = uint16(backend.Listener.Addr().(*net.TCPAddr).Port)
	return srv
}
