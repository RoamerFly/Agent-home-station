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
	inspect := f.String("inspect", "", "检查根目录中的安装位置和版本")
	from := f.String("from", "", "同批 ZIP 或已解压的组件文件夹")
	if err = f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("参数无效")
	}
	fmt.Printf("Windows 组件安装  %s\n", c.Revision[:8])
	interactive := len(args) == 0
	if *inspect != "" {
		if *pick != "" || *from != "" || *dest != "" || *add || *list {
			return errors.New("检查目录时只需 --inspect 路径")
		}
		return c.inspect(*inspect)
	}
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
		switch ask("\n回车新装，2 补装，3 检查目录，4 从 ZIP 或程序目录安装 ") {
		case "":
		case "2":
			*add = true
		case "3":
			return c.inspect(ask("已有根目录 "))
		case "4":
			*from = ask("拖入同批 ZIP 或含清单的程序目录 ")
			if *from == "" {
				return errors.New("未选择来源")
			}
			switch ask("回车新装，输入 2 补装 ") {
			case "":
			case "2":
				*add = true
			default:
				return errors.New("已取消")
			}
		default:
			return errors.New("未选择安装方式")
		}
		if *from == "" {
			*pick = ask("输入组件编号，多个用逗号分隔 ")
		}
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
	if *from != "" {
		if *pick != "" {
			return errors.New("指定 --from 后无需再选组件编号")
		}
		row, src, e := c.selectSource(*from)
		if e != nil {
			return e
		}
		defer src.Close()
		source = src
		rows = []component{row}
		if row.input != nil {
			fmt.Println("只复制同批清单中的程序文件，保留原目录，不复制个人数据。")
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
