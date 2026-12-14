package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"wechat-bot/internal/workspacefs"
)

type declaration struct {
	Required   []json.RawMessage `json:"dependencies"`
	Optional   []json.RawMessage `json:"optional_dependencies"`
	ID         string            `json:"id"`
	Version    string            `json:"version"`
	Protocol   int               `json:"host_protocol"`
	Revision   string            `json:"source_revision"`
	Standalone struct {
		Entrypoint string `json:"entrypoint"`
	} `json:"standalone"`
}
type found struct {
	declaration
	kind, path, problem string
	disabled, external  bool
}

var safeID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
var safeVersion = regexp.MustCompile(`^[0-9]+[.][0-9]+[.][0-9]+$`)

func groupFor(kind string) string {
	if kind == "application" {
		return "applications"
	}
	return "publictools"
}
func link(st os.FileInfo) bool {
	data, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return st.Mode()&os.ModeSymlink != 0 || ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
func regular(root *os.Root, name string) (*os.File, error) {
	st, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if link(st) || !st.Mode().IsRegular() {
		return nil, errors.New("不支持链接或特殊文件")
	}
	return workspacefs.OpenRegular(root, name)
}
func readDeclaration(root *os.Root, path string) (found, bool) {
	var item found
	for _, pair := range [][2]string{{"app.json", "application"}, {"plugin.json", "tool"}} {
		f, err := regular(root, pair[0])
		if os.IsNotExist(err) {
			continue
		}
		if item.kind != "" {
			if f != nil {
				f.Close()
			}
			item.problem = "同时存在 app.json 和 plugin.json，请将工作台和工具分别解压"
			return item, true
		}
		item.path, item.kind = path, pair[1]
		if err != nil {
			item.problem = "清单不可读取或是链接，请从原包重新解压"
			continue
		}
		b, e := io.ReadAll(io.LimitReader(f, 4<<20+1))
		f.Close()
		if e != nil || len(b) > 4<<20 || json.Unmarshal(b, &item.declaration) != nil || !safeID.MatchString(item.ID) || !safeVersion.MatchString(item.Version) {
			item.problem = "清单无效，请保留原目录并在新位置解压"
			if !safeID.MatchString(item.ID) {
				item.ID = ""
			}
			item.Version = ""
			continue
		}
		switch {
		case item.Protocol != 1:
			item.problem = "组件协议不兼容，请改用同批版本"
		case item.Standalone.Entrypoint == "":
			item.problem = "缺少独立入口，请核对是否为旧版受管组件"
		}
	}
	return item, item.kind != ""
}

func entries(root *os.Root) ([]os.DirEntry, error) {
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	files, err := f.ReadDir(-1)
	sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
	return files, err
}

// Scan nested ZIP wrappers only in the two component groups. Never follow
// reparse points, descend into a component, or walk known data/engine trees.
func skipTree(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "data", "userdata", "user-data", "user_data", "profiles", "cache", "logs", "models", "runtime", "runtimes", "engine", "engines", "media", "sessions", "config", "downloads", "workspaces", "node_modules", "__pycache__", "venv", "env", "数据", "模型":
		return true
	}
	return false
}

func scanGroup(root *os.Root, base string, wrapper bool) ([]found, error) {
	files, err := entries(root)
	if err != nil {
		return nil, err
	}
	var rows []found
	for _, file := range files {
		name := file.Name()
		if skipTree(name) {
			continue
		}
		path := filepath.Join(base, name)
		st, e := root.Lstat(name)
		if e != nil || link(st) {
			rows = append(rows, found{path: path, problem: "跳过链接或不可访问的目录，请改用普通文件夹"})
			continue
		}
		if !st.IsDir() {
			if strings.EqualFold(filepath.Ext(name), ".zip") {
				rows = append(rows, found{path: path, problem: "尚未解压，可用安装助手选取此 ZIP"})
			}
			continue
		}
		child, e := workspacefs.OpenExistingDirectory(root, name)
		if e != nil {
			return nil, fmt.Errorf("无法检查 %s", path)
		}
		item, ok := readDeclaration(child, path)
		if ok {
			rows = append(rows, item)
		} else {
			sub, e := scanGroup(child, path, true)
			if e != nil {
				child.Close()
				return nil, e
			}
			if !wrapper && len(sub) == 0 {
				rows = append(rows, found{path: path, problem: "未找到 app.json 或 plugin.json，请核对解压层级"})
			}
			rows = append(rows, sub...)
		}
		child.Close()
	}
	return rows, nil
}
func inventory(base *os.Root) ([]found, error) {
	var rows []found
	for _, name := range []string{"applications", "publictools"} {
		group, err := workspacefs.OpenExistingDirectory(base, name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("无法检查 %s，请确认它是普通目录", name)
		}
		if item, ok := readDeclaration(group, name); ok {
			rows = append(rows, item)
			group.Close()
			continue
		}
		list, e := scanGroup(group, name, false)
		group.Close()
		if e != nil {
			return nil, e
		}
		rows = append(rows, list...)
	}
	return rows, nil
}
func occurrences(rows []found, id string) []string {
	var locations []string
	for _, item := range rows {
		if item.ID == id {
			locations = append(locations, fmt.Sprintf("%s（%s）", item.path, item.Version))
		}
	}
	return locations
}
func (c catalog) lookup(id string) (component, bool) {
	for _, row := range c.Components {
		if row.ID == id {
			return row, true
		}
	}
	return component{}, false
}
func (c catalog) inspect(dest string) error {
	if dest == "" {
		return errors.New("请选择要检查的根目录")
	}
	path, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	base, err := workspacefs.OpenPath(path)
	if err != nil {
		return errors.New("请选普通目录，不能使用目录联接")
	}
	defer base.Close()
	if item, ok := readDeclaration(base, "."); ok {
		if item.problem != "" {
			return errors.New(item.problem)
		}
		row, known := c.lookup(item.ID)
		if !known || row.Kind != item.kind {
			return errors.New("该程序不在本批清单内，请核实来源")
		}
		fmt.Printf("单独组件 %s %s，组合安装位置 %s\n", item.ID, item.Version, filepath.Join(groupFor(item.kind), item.ID))
		if row.Version != item.Version || item.Revision != c.Revision {
			return fmt.Errorf("与本批版本 %s（%s）不同，请保留原程序和数据", row.Version, c.Revision[:8])
		}
		if err := copyMembers(base, nil, row); err != nil {
			return err
		}
		fmt.Println("同批程序文件已核对，未检查账号、授权或后端")
		return nil
	}
	if strings.EqualFold(filepath.Base(path), "applications") || strings.EqualFold(filepath.Base(path), "publictools") {
		return errors.New("请选上一级目录")
	}
	if err = c.inspectLinks(base); err != nil {
		return err
	}
	rows, err := inventory(base)
	if err != nil {
		return err
	}
	// Catch a folder placed directly at the root. Do not walk data directories.
	for _, r := range c.Components {
		if r.Kind == "station" {
			continue
		}
		if child, e := workspacefs.OpenExistingDirectory(base, r.ID); e == nil {
			if item, ok := readDeclaration(child, r.ID); ok {
				rows = append(rows, item)
			}
			child.Close()
		}
	}
	for _, r := range c.Components {
		if r.Kind == "station" {
			continue
		}
		history, e := workspacefs.OpenExistingDirectory(base, historyPath(r, ""))
		if e != nil {
			continue
		}
		j, e := readJournal(history, r.ID)
		history.Close()
		if e != nil {
			fmt.Println(r.Name, "请检查切换记录")
			continue
		}
		if j.Pending != nil {
			fmt.Println(r.Name, "切换中断，请选 7 恢复")
		}
		if j.Removed != nil {
			fmt.Println(r.Name, j.Removed.Tree.Version, "已移出，选 9 恢复程序")
		}
		if len(j.Backups) > 0 {
			fmt.Println(r.Name, "可回退到", j.Backups[len(j.Backups)-1].Tree.Version)
		}
	}
	if len(rows) == 0 {
		fmt.Println("本地程序目录未发现组件，外部登记单独显示")
	}
	seen := map[string]bool{}
	for _, item := range rows {
		fmt.Printf("%s  %s %s\n", item.path, item.ID, item.Version)
		if item.problem != "" {
			fmt.Println("  " + item.problem)
		}
		if item.ID == "" {
			continue
		}
		if !seen[item.ID] {
			if matches := occurrences(rows, item.ID); len(matches) > 1 {
				fmt.Println("  同一 ID 重复，请保留一个版本，其余移到组件目录外。", strings.Join(matches, "、"))
			}
			seen[item.ID] = true
		}
		r, ok := c.lookup(item.ID)
		if !ok || r.Kind != item.kind {
			fmt.Println("  不在同批清单内，请核实来源，未执行")
			continue
		}
		if !strings.EqualFold(item.path, filepath.FromSlash(r.Folder)) {
			fmt.Printf("  位置或层级不对，请将含清单的文件夹整体放到 %s\n", filepath.FromSlash(r.Folder))
		}
		if item.problem != "" {
			continue
		}
		if item.Version != r.Version || item.Revision != c.Revision {
			fmt.Printf("  与本批版本 %s（%s）不同，请保留原程序和数据\n", r.Version, c.Revision[:8])
			continue
		}
		if item.Standalone.Entrypoint != r.Entrypoint {
			fmt.Println("  入口与本批清单不一致，请重新解压")
			continue
		}
		dir, e := workspacefs.OpenExistingDirectory(base, item.path)
		if e != nil {
			return e
		}
		e = copyMembers(dir, nil, r)
		dir.Close()
		if e != nil {
			fmt.Println("  文件缺失或已改变，请从原包恢复。", e)
		} else {
			fmt.Println("  同批程序文件已核对，未检查账号、授权或后端")
		}
	}
	return nil
}
