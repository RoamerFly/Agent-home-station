// Package wechatdesktop hosts the existing WeChat account console in a
// dedicated process and data directory, without a station installation.
package wechatdesktop

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/admin"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/desktop"
	"wechat-bot/internal/workspacefs"
)

func Run(control io.Reader, out io.Writer) error {
	base, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(base, "AgentHome", "Workbenches", "wechat", "Private")
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	unlock, err := hostfile.TryLock(filepath.Join(dir, "desktop.lock"))
	if err != nil {
		return errors.New("微信工作台正在运行，或无法锁定数据目录")
	}
	defer unlock()
	// This is the dedicated EXE process. Never borrow the station worker,
	// credentials, model file, tool broker or workspace from its launcher.
	for _, item := range os.Environ() {
		k, _, _ := strings.Cut(item, "=")
		key := strings.ToUpper(k)
		if strings.HasPrefix(key, "WECHAT_") || strings.HasPrefix(key, "AGENT_STATION_") || strings.HasPrefix(key, "AHS_") {
			if err := os.Unsetenv(k); err != nil {
				return err
			}
		}
	}
	// Empty would re-enable the legacy default loopback endpoint.
	if err := os.Setenv("AGENT_STATION_URL", "disabled"); err != nil {
		return err
	}
	if err := os.Chdir(dir); err != nil {
		return err
	}
	m, err := admin.NewManagerWithRetiredDeviceControl(dir, filepath.Join(dir, "bot-state"), offline{})
	if err != nil {
		return err
	}
	defer m.Close()
	return desktop.RunWithHandler("wechat", control, out, func(host, token string, session http.HandlerFunc) (http.Handler, error) {
		return admin.NewDesktopHandler(m, host, token, session)
	})
}
