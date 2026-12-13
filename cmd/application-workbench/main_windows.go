// Windows application workbench entry. Each build binds a single application
// identity. Tool discovery is local and requires neither a station nor login.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/pluginhost"
)

var applicationID string // set by go build -ldflags "-X main.applicationID=bilibili"

func defaultToolRoot(exe string) string {
	dir := filepath.Dir(exe)
	if strings.EqualFold(filepath.Base(filepath.Dir(dir)), "applications") {
		dir = filepath.Dir(filepath.Dir(dir))
	}
	return filepath.Join(dir, "publictools")
}

func run(id, exe string, args []string, out, diagnostic io.Writer) error {
	switch id {
	case "bilibili", "douyin", "wechat":
	default:
		return errors.New("构建时未指定有效工作台")
	}
	options := flag.NewFlagSet(id, flag.ContinueOnError)
	options.SetOutput(diagnostic)
	list := options.Bool("list-tools", false, "检查公共工具目录，输出 JSON")
	root := options.String("tool-root", "", "指定公共工具目录")
	if err := options.Parse(args); err != nil {
		return err
	}
	if !*list || options.NArg() != 0 {
		options.Usage()
		return errors.New("请使用 --list-tools")
	}
	directory := *root
	if directory == "" {
		directory = defaultToolRoot(exe)
	}
	catalog, err := pluginhost.DiscoverTools(directory)
	if err != nil && !(*root == "" && errors.Is(err, os.ErrNotExist)) {
		return errors.New("无法读取公共工具目录，请检查位置、链接和访问权限")
	}
	return json.NewEncoder(out).Encode(struct {
		Application string `json:"application"`
		pluginhost.ToolCatalog
	}{id, catalog})
}

func main() {
	exe, err := os.Executable()
	if err == nil {
		err = run(applicationID, exe, os.Args[1:], os.Stdout, os.Stderr)
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
