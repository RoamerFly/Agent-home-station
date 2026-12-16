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
	action := f.String("action", "", "update 更新、rollback 回退、recover 恢复中断、remove 移出、restore 恢复移出的程序、register 登记、unregister 解除、disable 停用、enable 启用、rebind 恢复搬迁后的登记、tasks 检查任务、health 离线自检")
	verify := f.Bool("verify-start", false, "更新后运行本批程序的临时副本进行离线自检，失败自动恢复原程序")
	var dataRoots []string
	addDataRoot := func(value string) error {
		if strings.TrimSpace(value) == "" {
			return errors.New("请指定工作站数据目录")
		}
		path, e := filepath.Abs(value)
		if e != nil {
			return e
		}
		for _, existing := range dataRoots {
			if strings.EqualFold(path, existing) {
				return nil
			}
		}
		dataRoots = append(dataRoots, path)
		return nil
	}
	f.Func("data-root", "额外检查工作站数据目录，可重复指定", addDataRoot)
	taskRoot := f.String("task-root", "", "自选的项目 --state 目录、.jobs 目录或插件账本目录")
	wait := f.Duration("wait", 0, "自动等待任务结束及程序退出，例如 2m。默认不等待")
	inspect := f.String("inspect", "", "检查根目录中的安装位置和版本")
	from := f.String("from", "", "同批 ZIP 或已解压的组件文件夹，恢复搬迁时填原组合根目录")
	if err = f.Parse(args); err != nil {
		return err
	}
	if *verify && *action != "update" {
		return errors.New("--verify-start 仅用于 update，单独自检请用 --action health")
	}
	if *wait < 0 || (*wait != 0 || *taskRoot != "" || len(dataRoots) > 0) && *action != "tasks" && *action != "update" && *action != "rollback" && *action != "remove" {
		return errors.New("请为 tasks、update、rollback 或 remove 指定任务目录和非负等待时间")
	}
	if f.NArg() != 0 {
		return errors.New("参数无效")
	}
	fmt.Printf("Windows 组件安装  %s  (构建 %s)\n", c.ReleaseVersion, c.Revision[:8])
	interactive := len(args) == 0
	if *action != "" && (*inspect != "" || *list || *add || *from != "" && *action != "register" && *action != "rebind") {
		return errors.New("切换时请用 --action、--pick 和 --to")
	}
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
			fmt.Printf("%2d  %s  %s %s  (%s)\n", i+1, mark, r.Name, r.displayVersion(), r.ID)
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
		switch ask("\n回车新装，2 补装，3 检查目录，4 从 ZIP 或程序目录安装，5 更新，6 回退，7 恢复中断，8 移出，9 恢复移出的程序\n10 原位登记，11 解除登记，12 停用，13 启用，14 恢复搬迁后的登记，15 检查任务\n16 离线自检，17 更新并自检（失败自动恢复） ") {
		case "":
		case "2":
			*add = true
		case "3":
			return c.inspect(ask("已有根目录 "))
		case "5":
			*action = "update"
		case "6":
			*action = "rollback"
		case "7":
			*action = "recover"
		case "8":
			*action = "remove"
		case "9":
			*action = "restore"
		case "10":
			*action = "register"
			*from = ask("拖入同批独立组件目录（保留原位置） ")
			if *from == "" {
				return errors.New("未选择来源")
			}
		case "11":
			*action = "unregister"
		case "12":
			*action = "disable"
		case "13":
			*action = "enable"
		case "15":
			*action = "tasks"
		case "16":
			*action = "health"
		case "17":
			*action, *verify = "update", true
		case "14":
			*action = "rebind"
			*from = ask("搬迁前组合根目录的完整路径（原位置可以已不存在） ")
			if *from == "" {
				return errors.New("请填写原组合根目录")
			}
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
		if *add || *action != "" {
			*dest = ask("已有根目录（包含 applications 或 publictools 的那一层） ")
		} else {
			*dest = ask(`新文件夹完整路径，例如 D:\我的工作站 `)
		}
	}
	if *action == "rebind" {
		if *pick != "" || *from == "" || *dest == "" {
			return errors.New("请用 --action rebind --from 原组合根目录 --to 新组合根目录，无需选择组件")
		}
		fmt.Printf("原组合 %s\n现组合 %s\n", *from, *dest)
		fmt.Println("仅恢复新目录中的登记和停用状态。无法核实的外部程序将停用，不复制数据、启动程序或授权。")
		if interactive && !strings.EqualFold(ask("请退出相关程序，输入 Y 确认 "), "y") {
			return errors.New("已取消")
		}
		return c.rebind(*from, *dest)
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
		if row.input != nil && *action != "register" {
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
	if label, ok := map[string]string{"register": "原位登记", "unregister": "解除登记", "disable": "停用", "enable": "启用"}[*action]; ok {
		if len(rows) != 1 || rows[0].Kind == "station" {
			return errors.New("请选择一个独立工作台或工具")
		}
		if *action == "register" && rows[0].input == nil {
			return errors.New("原位登记需要 --from 已解压组件目录")
		}
		fmt.Printf("%s %s，组合目录 %s\n", label, rows[0].Name, root)
		if rows[0].input != nil {
			fmt.Println("原程序位置", filepath.Clean(rows[0].input.Name()))
		}
		if interactive && (*action == "unregister" || *action == "disable") {
			if err = previewImpact(root, rows[0], *action); err != nil {
				return err
			}
		}
		fmt.Println("只改变当前组合的发现和接入状态，不移动原程序或数据，不授予执行权限，不停止已有进程。")
		if interactive && !strings.EqualFold(ask("输入 Y 确认 "), "y") {
			return errors.New("已取消")
		}
		if err = manage(root, rows[0], *action); err != nil {
			return err
		}
		fmt.Println("已完成，请重新扫描或重新打开工作台。")
		return nil
	}
	if *action != "" {
		if len(rows) != 1 {
			return errors.New("每次只切换一个工作台或工具")
		}
		if *action == "health" || *verify {
			if rows[0].Kind == "station" {
				return errors.New("自检请选择一个工作台或公共工具")
			}
			fmt.Println("将按本批清单核对文件，运行临时副本做离线自检。使用样例数据，不连接账号、模型服务或平台。")
			if *action == "health" {
				fmt.Println("自检组件", rows[0].Name, filepath.Join(root, rows[0].Folder))
				if interactive && !strings.EqualFold(ask("输入 Y 确认 "), "y") {
					return errors.New("已取消")
				}
				return checkInstalled(root, rows[0])
			}
			rows[0].verifyStart = true
			fmt.Println("若自检失败，将自动恢复切换前的程序。")
		}
		if *action == "tasks" || *action == "update" || *action == "rollback" || *action == "remove" {
			if rows[0].Kind == "station" {
				return errors.New("请选择独立工作台或工具")
			}
			var prompt func(string) string
			if interactive {
				prompt = ask
				switch rows[0].ID {
				case "project-development":
					*taskRoot = ask("如用过独立项目工具，可拖入 --state 目录。回车只查默认位置 ")
				case "rvc", "station-speech":
					*taskRoot = ask("如有独立任务，可拖入配置文件旁的 .jobs 目录。回车只查默认位置 ")
				}
			}
			if interactive && rows[0].Kind == "tool" {
				for {
					value := ask("如有其他工作站数据目录，可逐个拖入，回车结束 ")
					if value == "" {
						break
					}
					if err = addDataRoot(value); err != nil {
						return err
					}
				}
			}
			rows[0].dataRoots = dataRoots
			if *taskRoot != "" {
				rows[0].taskRoot, err = filepath.Abs(*taskRoot)
				if err != nil {
					return err
				}
			}
			if err = reviewActivity(root, rows[0], *wait, prompt); err != nil {
				return err
			}
			if *action == "tasks" {
				return nil
			}
		}
		label := map[string]string{"update": "更新至本批", "rollback": "回退至上个版本", "recover": "恢复中断前的程序", "remove": "移出并保留原程序", "restore": "恢复移出的程序"}[*action]
		if label == "" {
			return errors.New("请选择 update、rollback、recover、remove 或 restore")
		}
		fmt.Printf("%s %s → %s\n", label, rows[0].Name, filepath.Join(root, rows[0].Folder))
		fmt.Println("请先在原应用中处理未结束的任务并退出。只切换程序目录，保留数据和原程序。")
		if interactive && *action != "recover" {
			if err = previewImpact(root, rows[0], *action); err != nil {
				return err
			}
		}
		if interactive && !strings.EqualFold(ask("输入 Y 确认 "), "y") {
			return errors.New("已取消")
		}
		if err = switchProgram(source, root, rows[0], *action); err != nil {
			return err
		}
		if *action != "remove" {
			fmt.Println("处理完成，请打开程序检查配置和任务。")
		}
		return nil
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
