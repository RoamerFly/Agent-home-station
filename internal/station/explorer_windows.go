package station

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	explorerShell = windows.NewLazySystemDLL("shell32.dll")
	explorerOLE   = windows.NewLazySystemDLL("ole32.dll")
	explorerParse = explorerShell.NewProc("SHParseDisplayName")
	explorerOpen  = explorerShell.NewProc("SHOpenFolderAndSelectItems")
	explorerInit  = explorerOLE.NewProc("CoInitializeEx")
	explorerDone  = explorerOLE.NewProc("CoUninitialize")
	explorerFree  = explorerOLE.NewProc("CoTaskMemFree")
)

func selectInExplorer(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("文件路径不可用")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}

	// COM initialization, calls and cleanup must run on the same thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const apartmentThreaded = 2
	if result, _, _ := explorerInit.Call(0, apartmentThreaded); int32(result) < 0 {
		return fmt.Errorf("无法初始化 Windows 文件资源管理器（0x%08X）", uint32(result))
	}
	defer explorerDone.Call()

	var item uintptr
	result, _, _ := explorerParse.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&item)), 0, 0)
	if int32(result) < 0 || item == 0 {
		return fmt.Errorf("Windows 无法定位该文件（0x%08X）", uint32(result))
	}
	defer explorerFree.Call(item)

	// A single absolute item ID opens its parent folder and selects the file.
	if result, _, _ := explorerOpen.Call(item, 0, 0, 0); int32(result) < 0 {
		return fmt.Errorf("Windows 未能打开并选中文件（0x%08X）", uint32(result))
	}
	return nil
}
