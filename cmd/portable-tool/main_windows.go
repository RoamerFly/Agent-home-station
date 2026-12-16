// Tool.exe is the owner's entrypoint. The station still talks MCP to
// runtime/main.py and cannot supply arbitrary local paths through this CLI.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "无法定位工具目录")
		os.Exit(1)
	}
	runtime := filepath.Join(filepath.Dir(exe), "runtime")
	python := filepath.Join(runtime, "python", "python.exe")
	entry := filepath.Join(runtime, "standalone.py")
	for _, file := range []string{python, entry, filepath.Join(runtime, "main.py"), filepath.Join(runtime, "python", "runtime-manifest.json")} {
		if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
			fmt.Fprintln(os.Stderr, "工具文件缺失，请重新解压整个工具目录。")
			os.Exit(1)
		}
	}
	args := append([]string{"-I", "-B", "-X", "utf8", entry}, os.Args[1:]...)
	cmd := exec.Command(python, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "无法启动随包环境，请检查工具目录。")
		os.Exit(1)
	}
}
