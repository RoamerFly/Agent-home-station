package desktop

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows owns the lifetime of both markers. No session URL, browser
// credential or stale PID file is shared with a later launcher.
func instanceKey(id string) (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	profile := strings.ToLower(filepath.Clean(filepath.Join(base, "AgentHome", "Workbenches", id)))
	return fmt.Sprintf("Local\\AgentHome.Workbench.%x", sha256.Sum256([]byte(profile))), nil
}

func mark(name string) (windows.Handle, error) {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	return windows.CreateEvent(nil, 1, 0, ptr)
}

// SingleWindow runs before opening the login, platform worker or any queues.
// Wait through a simultaneous launch or the short reload grace period.
func SingleWindow(id string, run func() error) error {
	key, err := instanceKey(id)
	if err != nil {
		return err
	}
	return singleWindow(key, run, activateWindow, 12*time.Second)
}

func singleWindow(key string, run func() error, activate func(string) bool, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		owner, err := mark(key)
		if err == nil {
			defer windows.CloseHandle(owner)
			return run()
		}
		if owner != 0 {
			windows.CloseHandle(owner)
		}
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return err
		}
		if activate(key) {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("工作台正在启动或已有窗口暂时无法唤起，请稍后重试")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

var (
	windowAPI  = windows.NewLazySystemDLL("user32.dll")
	windowText = windowAPI.NewProc("GetWindowTextW")
	iconic     = windowAPI.NewProc("IsIconic")
	showAsync  = windowAPI.NewProc("ShowWindowAsync")
	foreground = windowAPI.NewProc("SetForegroundWindow")
	flash      = windowAPI.NewProc("FlashWindow")
)

type windowSearch struct {
	key, marker string
	found       windows.HWND
}

func windowKey(key string, h windows.HWND) string {
	var pid uint32
	windows.GetWindowThreadProcessId(h, &pid)
	return fmt.Sprintf("%s.%d.%x", key, pid, h)
}

// Identify only the Edge window whose authenticated page echoed our random
// startup marker. Title changes and subsequent minimization do not affect it.
var enumWorkbenches = windows.NewCallback(func(h windows.HWND, q *windowSearch) uintptr {
	var class [64]uint16
	n, err := windows.GetClassName(h, &class[0], int32(len(class)))
	if err != nil || windows.UTF16ToString(class[:n]) != "Chrome_WidgetWin_1" {
		return 1
	}
	if q.marker != "" {
		var title [512]uint16
		windowText.Call(uintptr(h), uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
		if !strings.Contains(windows.UTF16ToString(title[:]), q.marker) {
			return 1
		}
	} else {
		name, _ := windows.UTF16PtrFromString(windowKey(q.key, h))
		event, err := windows.OpenEvent(windows.SYNCHRONIZE, false, name)
		if err != nil {
			return 1
		}
		windows.CloseHandle(event)
	}
	q.found = h
	return 0
})

func findWindow(key, marker string) windows.HWND {
	q := &windowSearch{key: key, marker: marker}
	windows.EnumWindows(enumWorkbenches, unsafe.Pointer(q))
	return q.found
}

func registerWindow(ctx context.Context, id, marker string) windows.Handle {
	key, err := instanceKey(id)
	if err != nil {
		return 0
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if h := findWindow(key, marker); h != 0 {
			// A reload may briefly share the old page's marker handle.
			event, _ := mark(windowKey(key, h))
			return event
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(40 * time.Millisecond):
		}
	}
	return 0
}

// AppWindow only addresses an existing, registered workbench window.
// It never starts an executable or attaches to a platform account.
func AppWindow(id string, focus bool) bool {
	switch id {
	case "bilibili", "douyin", "wechat":
	default:
		return false
	}
	key, err := instanceKey(id)
	if err != nil {
		return false
	}
	if focus {
		return activateWindow(key)
	}
	return findWindow(key, "") != 0
}

func activateWindow(key string) bool {
	h := uintptr(findWindow(key, ""))
	if h == 0 {
		return false
	}
	if minimized, _, _ := iconic.Call(h); minimized != 0 {
		showAsync.Call(h, windows.SW_RESTORE)
	}
	if ok, _, _ := foreground.Call(h); ok == 0 {
		// Windows can keep another foreground app in control.
		flash.Call(h, 1)
	}
	return true
}
