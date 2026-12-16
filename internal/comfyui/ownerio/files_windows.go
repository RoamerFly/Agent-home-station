// Package ownerio handles standalone ComfyUI job files and exports.
package ownerio

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"wechat-bot/internal/comfyui/workflow"
)

func LoadJSON(path string, target any) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	raw, err := workflow.ReadRegular(path, workflow.MaxJSON)
	if err != nil {
		return err
	}
	return workflow.StrictDecode([]byte(strings.TrimPrefix(string(raw), "\ufeff")), target)
}

// Publish without replacement. Callers must never partially overwrite a
// receipt or output, including when two submissions use the same ticket.
func Publish(path string, data []byte) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".comfy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	src, err := windows.UTF16PtrFromString(f.Name())
	if err != nil {
		return err
	}
	dest, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFile(src, dest)
}
