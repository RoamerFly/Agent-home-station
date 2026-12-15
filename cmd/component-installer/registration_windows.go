package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"wechat-bot/internal/componentactivity"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/workspacefs"
)

func overlap(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && filepath.IsLocal(rel)
}

func manage(dest string, c component, action string) error {
	if c.Kind == "station" {
		return errors.New("请选独立工作台或工具")
	}
	if strings.EqualFold(filepath.Base(dest), "applications") || strings.EqualFold(filepath.Base(dest), "publictools") {
		return errors.New("请选择组件目录的上一级")
	}
	base, err := workspacefs.OpenPath(dest)
	if err != nil {
		return errors.New("请选现有组合根目录")
	}
	defer base.Close()
	items, err := inventory(base)
	if err != nil {
		return err
	}
	matches := occurrences(items, c.ID)
	groupName := groupFor(c.Kind)
	if action == "register" {
		if c.input == nil {
			return errors.New("原位登记请选择已解压的程序目录")
		}
		path := filepath.Clean(c.input.Name())
		for _, name := range []string{"applications", "publictools", "data", historyRoot} {
			if overlap(filepath.Join(dest, name), path) || overlap(path, dest) {
				return errors.New("请选两个组件目录和数据目录以外的独立程序目录")
			}
		}
		if len(matches) != 0 {
			return fmt.Errorf("已存在 %s，请先处理原组件", strings.Join(matches, "、"))
		}
		if err = copyMembers(c.input, nil, c); err != nil {
			return err
		}
	}
	group, err := workspacefs.EnsureDirectory(base, groupName)
	if err != nil {
		return err
	}
	defer group.Close()
	var releaseJob func()
	defer func() {
		if releaseJob != nil {
			releaseJob()
		}
	}()
	return componentrefs.Edit(group, func(refs componentrefs.Entries) error {
		item := refs[c.ID]
		external := item.Directory != ""
		switch action {
		case "register":
			if external {
				return errors.New("已有同 ID 的外部登记，请先解除，不会替换旧目录")
			}
			if _, e := group.Lstat(c.ID); !os.IsNotExist(e) {
				return errors.New("本地已有同名位置，请先检查目录")
			}
			descriptor := "plugin.json"
			if c.Kind == "application" {
				descriptor = "app.json"
			}
			if len(c.Dependencies) > 0 {
				available, e := dependencyInventory(base, c.ID)
				if e != nil {
					return e
				}
				if e = checkRequired([]component{c}, available); e != nil {
					return e
				}
			}
			item.Directory = filepath.Clean(c.input.Name())
			item.Manifest = c.Members[descriptor].SHA256
			item.Python = c.Members["runtime/python/runtime-manifest.json"].SHA256
			refs[c.ID] = item
		case "unregister":
			if external && componentactivity.Supported(c.ID) {
				release, e := componentactivity.Lock(item.Directory)
				if e != nil {
					return e
				}
				releaseJob = release
				n, e := componentactivity.Pending(item.Directory)
				if e != nil {
					return e
				}
				if n > 0 {
					return busyJobs
				}
			}
			if !external {
				return errors.New("没有该组件的外部登记")
			}
			if err = previewImpact(dest, c, action); err != nil {
				return err
			}
			if item.Disabled {
				refs[c.ID] = componentrefs.Entry{Disabled: true}
			} else {
				delete(refs, c.ID)
			}
		case "disable", "enable":
			if action == "disable" && !item.Disabled {
				if err = previewImpact(dest, c, action); err != nil {
					return err
				}
			}
			if external {
				if len(matches) > 0 {
					return errors.New("同一组件同时有外部登记和本地目录，请先解决重复")
				}
				if action == "enable" {
					if !verifiedExternal(item, c) {
						return errors.New("请用登记时的同批助手核对外部程序，目录已移动或被替换时请重新登记")
					}
				}
			} else {
				if len(matches) != 1 || !strings.EqualFold(itemsPath(items, c.ID), filepath.FromSlash(c.Folder)) {
					return errors.New("请先检查该组件的安装位置和版本")
				}
				for _, p := range items {
					if p.ID == c.ID && (p.kind != c.Kind || p.problem != "") {
						return errors.New("该组件缺少兼容的独立入口")
					}
				}
			}
			item.Disabled = action == "disable"
			if item.Disabled || external {
				refs[c.ID] = item
			} else {
				delete(refs, c.ID)
			}
		default:
			return errors.New("未知登记操作")
		}
		return nil
	})
}

func verifiedExternal(item componentrefs.Entry, c component) bool {
	desc := "plugin.json"
	if c.Kind == "application" {
		desc = "app.json"
	}
	if item.Manifest != c.Members[desc].SHA256 || item.Python != c.Members["runtime/python/runtime-manifest.json"].SHA256 {
		return false
	}
	root, err := item.Open(desc)
	if err != nil {
		return false
	}
	defer root.Close()
	return copyMembers(root, nil, c) == nil
}

func (c catalog) rebind(old, dest string) error {
	old, dest = filepath.Clean(old), filepath.Clean(dest)
	for _, path := range []string{old, dest} {
		name := filepath.Base(path)
		if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || strings.EqualFold(name, "applications") || strings.EqualFold(name, "publictools") {
			return errors.New("请填写本机组合根目录的完整路径，不要选 applications 或 publictools")
		}
	}
	if strings.EqualFold(old, dest) {
		return errors.New("原目录和新目录相同，请用选项 3 检查")
	}
	base, err := workspacefs.OpenPath(dest)
	if err != nil {
		return errors.New("请选搬迁后实际存在的普通组合根目录")
	}
	defer base.Close()
	items, err := inventory(base)
	if err != nil {
		return err
	}
	var groups []*os.Root
	for _, name := range []string{"applications", "publictools"} {
		group, e := workspacefs.OpenExistingDirectory(base, name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		defer group.Close()
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		return errors.New("新目录缺少 applications 或 publictools，请检查搬迁位置")
	}
	var paused []string
	n, err := componentrefs.RebindMoved(old, groups, func(group string, refs componentrefs.Entries) error {
		for id, item := range refs {
			if item.Directory == "" {
				continue
			} // Preserve disabled local entries.
			if rel, e := filepath.Rel(old, item.Directory); e == nil && filepath.IsLocal(rel) {
				item.Directory = filepath.Join(dest, rel)
			}
			row, known := c.lookup(id)
			conflict := overlap(item.Directory, dest) || len(occurrences(items, id)) != 0
			for _, name := range []string{"applications", "publictools", "data", historyRoot} {
				conflict = conflict || overlap(filepath.Join(dest, name), item.Directory)
			}
			if conflict || !known || row.Kind == "station" || groupFor(row.Kind) != group || !verifiedExternal(item, row) {
				item.Disabled = true
				paused = append(paused, id)
			}
			refs[id] = item
		}
		return nil
	})
	if err != nil {
		return err
	}
	if n == 0 {
		fmt.Println("未找到需要恢复的登记，已绑定当前位置的记录保持原样。")
		return nil
	}
	fmt.Printf("已恢复 %d 项登记或停用记录。请用选项 3 检查新目录。\n", n)
	if len(paused) > 0 {
		fmt.Println("以下外部程序未通过核对，已停用。请核对位置、版本及重复项后再启用或重新登记。", strings.Join(paused, "、"))
	}
	return nil
}

func (c catalog) inspectLinks(base *os.Root, states map[string]componentrefs.Entry) error {
	for _, kind := range []string{"application", "tool"} {
		root, e := workspacefs.OpenExistingDirectory(base, groupFor(kind))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		refs, e := componentrefs.Load(root)
		root.Close()
		if e != nil {
			return e
		}
		for id, r := range refs {
			states[filepath.Join(groupFor(kind), id)] = r
			if r.Disabled {
				fmt.Println(id, "已在本组合停用")
			}
			if r.Directory == "" {
				continue
			}
			fmt.Println(id, "原位登记", r.Directory)
			descriptor := "plugin.json"
			if kind == "application" {
				descriptor = "app.json"
			}
			ext, err := r.Open(descriptor)
			if err != nil {
				fmt.Println("  【故障】无法核对外部目录，请先解除再登记")
				continue
			}
			row, ok := c.lookup(id)
			if !ok || row.Kind != kind || row.Members[descriptor].SHA256 != r.Manifest {
				fmt.Println("  其他批次登记，请使用对应的安装助手核对")
			} else if err = copyMembers(ext, nil, row); err != nil {
				fmt.Println("  【故障】文件核对失败", err)
			} else {
				fmt.Println("  程序文件已核对，未授予执行权限")
				if _, e := base.Lstat(filepath.Join(groupFor(kind), id)); os.IsNotExist(e) {
					fmt.Println("  " + row.nextStep(r, false))
				} else {
					fmt.Println("  【冲突】本地有同名位置或无法核实，先检查本地目录。")
				}
			}
			ext.Close()
		}
	}
	return nil
}
