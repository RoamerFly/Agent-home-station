// Package obslaunch opens a reviewed, independent OBS viewer. The hosting
// UI receives a startup acknowledgement, never the viewer URL or any frames.
package obslaunch

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
)

type Source struct {
	Directory string `json:"directory"`
	Version   string `json:"version"`
	Manifest  string `json:"manifest"`
	Binary    string `json:"binary"`
}
type Request struct {
	Action   string `json:"action"`
	Selected Source `json:"selected"`
}

var errUnavailable = errors.New("请在 publictools 放入并启用一份完整的 obs-preview 0.1.4 或兼容版本，检查是否有重复目录")
var errChanged = errors.New("OBS 独立包已变化，请重新核对来源")

func review(root string) (Source, error) {
	if !filepath.IsAbs(root) {
		return Source{}, errUnavailable
	}
	c, e := pluginhost.DiscoverTools(root)
	if e != nil {
		return Source{}, errUnavailable
	}
	var src Source
	for _, p := range c.Tools {
		if p.ID != "obs-preview" {
			continue
		}
		if src.Directory != "" || p.Status != "ready" || p.Standalone == nil || p.Standalone.Mode != "desktop" || p.Standalone.Entrypoint != "Tool.exe" || len(p.Dependencies) > 0 || !pluginhost.DependencyCompatible(">=0.1.4 <0.2.0", p.Version) {
			return Source{}, errUnavailable
		}
		dir := p.ProgramDirectory(root)
		f, e := localinput.Open(filepath.Join(dir, "plugin.json"))
		if e != nil {
			return Source{}, errUnavailable
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		var m struct{ Files map[string]string }
		if e != nil || len(b) > 1<<20 || fmt.Sprintf("%x", sha256.Sum256(b)) != p.DescriptorSHA256 || json.Unmarshal(b, &m) != nil || len(m.Files["Tool.exe"]) != 64 {
			return Source{}, errChanged
		}
		src = Source{Directory: dir, Version: p.Version, Manifest: p.DescriptorSHA256, Binary: m.Files["Tool.exe"]}
	}
	if src.Directory == "" {
		return Source{}, errUnavailable
	}
	return src, nil
}

// Always rediscover by ID. Neither endpoint accepts an executable path,
// command line, OBS port or password from the caller.
func Handle(ctx context.Context, root string, q Request, live func() bool) (any, error) {
	return handle(ctx, root, q, live, start)
}
func handle(ctx context.Context, root string, q Request, live func() bool, open func(context.Context, string) error) (any, error) {
	src, e := review(root)
	if e != nil {
		return nil, e
	}
	if ctx.Err() != nil || !live() {
		return nil, errChanged
	}
	if q.Action == "inspect" {
		return src, nil
	}
	if q.Action != "open" || src != q.Selected {
		return nil, errChanged
	}
	path := filepath.Join(src.Directory, "Tool.exe")
	f, e := localinput.Open(path)
	if e != nil {
		return nil, errChanged
	}
	defer f.Close()
	h := sha256.New()
	if n, e := io.Copy(h, f); e != nil || n != f.Size || fmt.Sprintf("%x", h.Sum(nil)) != src.Binary || ctx.Err() != nil || !live() {
		return nil, errChanged
	}
	if e = open(ctx, path); e != nil {
		return nil, e
	}
	return map[string]bool{"opened": true}, nil
}

func start(ctx context.Context, path string) error {
	failed := errors.New("未收到 OBS 预览窗口的启动回执，请检查 Microsoft Edge 和工具目录")
	cmd := exec.Command(path, "--open")
	cmd.Dir = filepath.Join(os.Getenv("SystemRoot"), "System32")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	for _, k := range []string{"SystemRoot", "SystemDrive", "WINDIR", "ProgramFiles", "ProgramFiles(x86)", "ProgramData", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "TEMP", "TMP", "USERNAME", "USERDOMAIN", "HOMEDRIVE", "HOMEPATH"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "PATH="+cmd.Dir)
	reader, writer, e := os.Pipe()
	if e != nil {
		return failed
	}
	defer reader.Close()
	cmd.Stdout = writer
	e = cmd.Start()
	writer.Close()
	if e != nil {
		return failed
	}
	go func() { _ = cmd.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		const signal = "obs-window-ready\n"
		b := make([]byte, len(signal))
		_, e := io.ReadFull(reader, b)
		ready <- e == nil && string(b) == signal
	}()
	timer := time.NewTimer(35 * time.Second)
	defer timer.Stop()
	select {
	case ok := <-ready:
		if ok {
			return nil
		}
	case <-timer.C:
	case <-ctx.Done():
	}
	_ = cmd.Process.Kill()
	return failed
}
