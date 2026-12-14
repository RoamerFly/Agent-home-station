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
	"wechat-bot/internal/workbench/desktop"
)

var applicationID string // set by go build -ldflags "-X main.applicationID=bilibili"

type applicationAction interface {
	selected() bool
	execute(input string, out io.Writer) error
}

var desktopApp string
var openDesktop func(string, bool, io.Writer) error
var bindApplication func(string, *flag.FlagSet) applicationAction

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
	if openDesktop != nil && id == desktopApp && (len(args) == 0 || len(args) == 1 && args[0] == "--desktop-stdio") {
		if len(args) != 0 {
			return openDesktop(id, true, out)
		}
		return desktop.SingleWindow(id, func() error { return openDesktop(id, false, out) })
	}
	options := flag.NewFlagSet(id, flag.ContinueOnError)
	options.SetOutput(diagnostic)
	list := options.Bool("list-tools", false, "检查公共工具目录，输出 JSON")
	root := options.String("tool-root", "", "指定公共工具目录")
	task := options.Bool("project-task", false, "调用已批准的项目开发工具，标准输入为一条 JSON 请求")
	var project projectOptions
	options.StringVar(&project.input, "input", "", "本次选定的只读文件")
	options.StringVar(&project.state, "state", "", "任务数据目录")
	options.StringVar(&project.session, "session", "", "工作台访问已授权目录的会话 ID")
	options.StringVar(&project.approved, "approved-sha256", "", "主人批准的工具程序 SHA-256")
	var business applicationAction
	if bindApplication != nil {
		business = bindApplication(id, options)
	}
	if err := options.Parse(args); err != nil {
		return err
	}
	if business != nil && business.selected() {
		if *list || *task || options.NArg() != 0 || *root != "" || project.state != "" || project.approved != "" || project.session != "" {
			return errors.New("应用操作不能与公共工具操作混用")
		}
		return business.execute(project.input, out)
	}
	if *list == *task || options.NArg() != 0 {
		options.Usage()
		return errors.New("请选择一项操作")
	}
	directory := *root
	if directory == "" {
		directory = defaultToolRoot(exe)
	}
	catalog, err := pluginhost.DiscoverTools(directory)
	if err != nil && !(*root == "" && errors.Is(err, os.ErrNotExist)) {
		return errors.New("无法读取公共工具目录，请检查位置、链接和访问权限")
	}
	if *task {
		return project.invoke(id, directory, catalog, os.Stdin, out)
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
