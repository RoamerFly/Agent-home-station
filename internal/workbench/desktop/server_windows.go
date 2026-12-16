// Package desktop serves the embedded workbench on a private loopback port.
package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func handler(host, token string, assets fs.FS, api http.Handler, lifetime http.HandlerFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /session", lifetime)
	mux.Handle("POST /api/", api)
	mux.Handle("GET /api/local/media/", api)
	mux.Handle("GET /", http.FileServerFS(assets))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Host != host || (r.Method != http.MethodGet && (r.Method != http.MethodPost || r.Header.Get("Origin") != "http://"+host || r.Header.Get("X-Workbench") != token)) {
			http.Error(w, "拒绝访问", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// A streamed request tracks the actual page, including when Edge reuses an
// existing browser process. Allow reloads without keeping an orphan server.
func Run(id string, assets fs.FS, api http.Handler, control io.Reader, output io.Writer) error {
	return RunWithHandler(id, control, output, func(host, token string, session http.HandlerFunc) (http.Handler, error) {
		return handler(host, token, assets, api, session), nil
	})
}

// RunWindow acknowledges the first authenticated page, not just a successful
// process launch. The window then runs independently from its opener.
func RunWindow(id string, assets fs.FS, api http.Handler, ready func()) error {
	var once sync.Once
	return RunWithHandler(id, nil, nil, func(host, token string, session http.HandlerFunc) (http.Handler, error) {
		return handler(host, token, assets, api, func(w http.ResponseWriter, r *http.Request) {
			once.Do(ready)
			session(w, r)
		}), nil
	})
}

// RunWithHandler allows an existing console to retain its session and CSRF
// protocol. The handler must authorize the launch token before tracking a page.
func RunWithHandler(id string, control io.Reader, output io.Writer, factory func(string, string, http.HandlerFunc) (http.Handler, error)) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	host, token := ln.Addr().String(), rand.Text()
	url := "http://" + host + "/#" + token
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var mu sync.Mutex
	clients := 0
	idle := time.AfterFunc(2*time.Minute, stop)
	defer idle.Stop()
	session := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		clients++
		idle.Stop()
		mu.Unlock()
		defer func() {
			mu.Lock()
			clients--
			if clients == 0 {
				idle.Reset(4 * time.Second)
			}
			mu.Unlock()
		}()
		w.Header().Set("Content-Type", "text/plain")
		if control == nil && (id == "bilibili" || id == "douyin" || id == "wechat") {
			marker := rand.Text()[:12]
			w.Header().Set("X-Workbench-Window", marker)
			if http.NewResponseController(w).Flush() != nil {
				return
			}
			if h := registerWindow(r.Context(), id, marker); h != 0 {
				defer windows.CloseHandle(h)
			}
		}
		fmt.Fprintln(w, "ready")
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	}
	h, err := factory(host, token, session)
	if err != nil {
		return err
	}
	server := http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	defer server.Close()
	if control != nil {
		if _, err = fmt.Fprintln(output, url); err != nil {
			return err
		}
		go func() { _, _ = io.Copy(io.Discard, control); stop() }()
	} else if err = launch(id, url); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case err = <-done:
		return err
	}
}

func launch(id, url string) error {
	base, e := os.UserCacheDir()
	if e != nil {
		return e
	}
	for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), base} {
		if !filepath.IsAbs(root) {
			continue
		}
		exe := filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe")
		if st, e := os.Stat(exe); e != nil || !st.Mode().IsRegular() {
			continue
		}
		cmd := exec.Command(exe, "--no-first-run", "--no-default-browser-check", "--user-data-dir="+filepath.Join(base, "AgentHome", "Workbenches", id, "Edge"), "--app="+url)
		if err := cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
		// Keep redirected CLI streams and existing terminals untouched.
		kernel := windows.NewLazySystemDLL("kernel32.dll")
		var ids [2]uint32
		n, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&ids[0])), 2)
		if n == 1 && ids[0] == uint32(os.Getpid()) {
			window, _, _ := kernel.NewProc("GetConsoleWindow").Call()
			if window != 0 {
				windows.NewLazySystemDLL("user32.dll").NewProc("ShowWindow").Call(window, 0)
			}
		}
		return nil
	}
	return errors.New("未找到 Microsoft Edge，请安装后重新打开工作台。命令行功能可单独使用")
}
