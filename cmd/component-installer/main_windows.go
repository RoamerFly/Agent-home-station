package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"wechat-bot/internal/workspacefs"
)

func run(args []string, reader *bufio.Reader) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	source, err := workspacefs.OpenPath(filepath.Dir(exe))
	if err != nil {
		return err
	}
	defer source.Close()
	c, err := load(source)
	if err != nil {
		return err
	}
	f := flag.NewFlagSet("安装组件", flag.ContinueOnError)
	pick := f.String("pick", "", "逗号分隔的组件 ID 或编号")
	dest := f.String("to", "", "新目录完整路径，补装时为已有工作站或组合根目录")
	add := f.Bool("add", false, "补装一个未安装的工作台或工具")
	list := f.Bool("list", false, "仅列出组件")
	if err = f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("参数无效")
	}
	fmt.Printf("Windows 组件安装  %s\n", c.Revision[:8])
	interactive := len(args) == 0
	if interactive || *list {
		for i, r := range c.Components {
			mark := "待下载"
			if st, e := source.Lstat(r.Archive); e == nil && st.Mode().IsRegular() {
				mark = "已找到"
			}
			fmt.Printf("%2d  %s  %s %s  (%s)\n", i+1, mark, r.Name, r.Version, r.ID)
		}
		if *list {
			return nil
		}
	}
	ask := func(s string) string {
		fmt.Print(s)
		v, _ := reader.ReadString('\n')
		return strings.Trim(strings.TrimSpace(v), "\"")
	}
	if interactive {
		switch ask("\n回车新装，输入 2 为已有目录补装一个组件 ") {
		case "":
		case "2":
			*add = true
		default:
			return errors.New("未选择安装方式")
		}
		*pick = ask("输入组件编号，多个用逗号分隔 ")
		if *add {
			*dest = ask("已有根目录（包含 applications 或 publictools 的那一层） ")
		} else {
			*dest = ask(`新文件夹完整路径，例如 D:\我的工作站 `)
		}
	}
	selected := map[string]bool{}
	for _, token := range strings.FieldsFunc(*pick, func(r rune) bool { return strings.ContainsRune(" ,，、\t", r) }) {
		if n, e := strconv.Atoi(token); e == nil && n > 0 && n <= len(c.Components) {
			token = c.Components[n-1].ID
		}
		selected[token] = true
	}
	var rows []component
	for _, r := range c.Components {
		if selected[r.ID] {
			rows = append(rows, r)
			delete(selected, r.ID)
		}
	}
	if len(selected) != 0 || len(rows) == 0 || *dest == "" {
		return errors.New("请核对组件编号和目标路径")
	}
	root, err := filepath.Abs(*dest)
	if err != nil {
		return err
	}
	fmt.Println("安装位置", root)
	for _, r := range rows {
		folder := r.Folder
		if r.Kind == "station" {
			folder = "."
		}
		fmt.Printf("  %s → %s\n", r.Name, filepath.Join(folder, r.Entrypoint))
		if len(r.Requirements) > 0 {
			fmt.Println("  另需", strings.Join(r.Requirements, "、"))
		}
	}
	if interactive && !strings.EqualFold(ask("只安装程序，不启动或授权。输入 Y 确认 "), "y") {
		return errors.New("已取消")
	}
	if err = install(source, root, rows, *add); err != nil {
		return err
	}
	fmt.Println("安装完成，请从上面列出的位置打开程序。")
	return nil
}
func main() {
	reader := bufio.NewReader(os.Stdin)
	err := run(os.Args[1:], reader)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if len(os.Args) == 1 {
		fmt.Print("按回车关闭。")
		reader.ReadString('\n')
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		os.Exit(1)
	}
}
