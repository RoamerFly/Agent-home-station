//go:build windows

package agenthost

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestHostDirectoryRejectsJunctionAncestor(t *testing.T) {
	base, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(base, "mount")
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", mount, outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v %s", err, output)
	}
	root := filepath.Join(mount, "work")
	host := Host{Config: Config{Mode: "files", Roots: []string{root}, TimeoutSeconds: 60, OutputBytes: 16000}}
	for _, name := range []string{"server_list", "server_write"} {
		path := root
		if name == "server_write" {
			path = filepath.Join(path, "blocked.txt")
		}
		raw, _ := json.Marshal(map[string]string{"path": path, "content": "blocked"})
		if result, err := host.Call(t.Context(), name, raw); err == nil || result != nil || strings.Contains(err.Error(), outside) {
			t.Fatal(name, result, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "work", "blocked.txt")); !os.IsNotExist(err) {
		t.Fatal("junction write", err)
	}
}
