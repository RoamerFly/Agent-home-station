package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
			item.Directory = filepath.Clean(c.input.Name())
			item.Manifest = c.Members[descriptor].SHA256
			item.Python = c.Members["runtime/python/runtime-manifest.json"].SHA256
			refs[c.ID] = item
		case "unregister":
			if !external {
				return errors.New("没有该组件的外部登记")
			}
			if err = checkDependents(items, c.ID); err != nil {
				return err
			}
			delete(refs, c.ID)
		case "disable", "enable":
			if external {
				if len(matches) > 0 {
					return errors.New("同一组件同时有外部登记和本地目录，请先解决重复")
				}
				if action == "enable" {
					descriptor := "plugin.json"
					if c.Kind == "application" {
						descriptor = "app.json"
					}
					ext, e := item.Open(descriptor)
					if e != nil {
						return errors.New("外部目录已移动或被替换，请重新登记")
					}
					ext.Close()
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

func (c catalog) inspectLinks(base *os.Root) error {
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
				fmt.Println("  无法核对外部目录，请先解除再登记")
				continue
			}
			row, ok := c.lookup(id)
			if !ok || row.Kind != kind || row.Members[descriptor].SHA256 != r.Manifest {
				fmt.Println("  其他批次登记，请使用对应的安装助手核对")
			} else if err = copyMembers(ext, nil, row); err != nil {
				fmt.Println("  文件核对失败", err)
			} else {
				fmt.Println("  程序文件已核对，未授予执行权限")
			}
			ext.Close()
		}
	}
	return nil
}
