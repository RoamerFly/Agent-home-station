// Package localinput pins one owner-selected Windows file for the duration
// of a local operation. Tool arguments contain only resource references.
package localinput

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/workspacefs"
)

type File struct {
	*os.File
	Size     int64
	Revision string
}

var ErrUnavailable = errors.New("selected file unavailable")

func Open(name string) (*File, error) {
	if name == "" {
		return nil, ErrUnavailable
	}
	full, err := filepath.Abs(name)
	if err != nil || strings.HasPrefix(full, `\\`) || strings.Contains(strings.TrimPrefix(full, filepath.VolumeName(full)), ":") ||
		!filepath.IsLocal(filepath.Base(full)) {
		return nil, ErrUnavailable
	}
	dir, err := workspacefs.OpenPath(filepath.Dir(full))
	if err != nil {
		return nil, ErrUnavailable
	}
	defer dir.Close()
	before, err := dir.Lstat(filepath.Base(full))
	if err != nil || !before.Mode().IsRegular() {
		return nil, ErrUnavailable
	}
	path, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return nil, ErrUnavailable
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, ErrUnavailable
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(h)
		return nil, ErrUnavailable
	}
	f := os.NewFile(uintptr(h), full)
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(before, st) {
		f.Close()
		return nil, ErrUnavailable
	}
	// This is a source revision, not a content digest. Content receipts
	// cover only bytes actually processed by the requested operation.
	tag := fmt.Sprintf("%s\x00%d:%d:%d:%d:%d", full, info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, st.Size(), st.ModTime().UnixNano())
	return &File{f, st.Size(), fmt.Sprintf("%x", sha256.Sum256([]byte(tag)))}, nil
}
