package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workspacefs"
)

// Look at the manifests of registered programs too. Never start an
// executable to find out what it needs. An unavailable registration
// stays visible as a warning, so it can still be unregistered.
func dependencyInventory(base *os.Root, skip string) ([]found, error) {
	items, err := inventory(base)
	if err != nil {
		return nil, err
	}
	for _, kind := range []string{"application", "tool"} {
		root, e := workspacefs.OpenExistingDirectory(base, groupFor(kind))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		refs, e := componentrefs.Load(root)
		root.Close()
		if e != nil {
			return nil, e
		}
		descriptor := "plugin.json"
		if kind == "application" {
			descriptor = "app.json"
		}
		for i := range items {
			if items[i].kind == kind {
				items[i].disabled = refs[items[i].ID].Disabled
			}
		}
		for id, ref := range refs {
			if id == skip || ref.Directory == "" {
				continue
			}
			path := "外部登记 " + id
			ext, e := ref.Open(descriptor)
			if e != nil {
				fmt.Println(path, "暂不可用，未核实其依赖")
				continue
			}
			row, ok := readDeclaration(ext, path)
			ext.Close()
			if !ok || row.ID != id || row.kind != kind || row.problem != "" {
				fmt.Println(path, "清单异常，未核实其依赖")
				continue
			}
			row.disabled, row.external = ref.Disabled, true
			items = append(items, row)
		}
	}
	return items, nil
}

func parseDependencies(raw []json.RawMessage, label string) (pluginhost.Dependencies, error) {
	b, err := json.Marshal(raw)
	var deps pluginhost.Dependencies
	if err != nil || json.Unmarshal(b, &deps) != nil {
		return nil, fmt.Errorf("无法核对 %s 的依赖，请先检查清单", label)
	}
	for _, dep := range deps {
		if !safeID.MatchString(dep.ID) {
			return nil, fmt.Errorf("%s 的依赖编号无效", label)
		}
	}
	return deps, nil
}

// Only a unique enabled declaration at its canonical location, a verified
// registration or a package in the same selection can satisfy a requirement.
func checkRequired(rows []component, installed []found) error {
	versions := map[string][]string{}
	for _, row := range rows {
		versions[row.ID] = append(versions[row.ID], row.Version)
	}
	for _, item := range installed {
		if !item.external && !strings.EqualFold(item.path, filepath.Join(groupFor(item.kind), item.ID)) {
			continue
		}
		version := item.Version
		if item.disabled || item.problem != "" {
			version = ""
		}
		versions[item.ID] = append(versions[item.ID], version)
	}
	for _, row := range rows {
		deps, err := parseDependencies(row.Dependencies, row.ID)
		if err != nil {
			return err
		}
		for _, dep := range deps {
			options := versions[dep.ID]
			if dep.ID == row.ID || len(options) != 1 || !pluginhost.DependencyCompatible(dep.Version, options[0]) {
				return fmt.Errorf("%s 需要 %s。请一起选择，或先核对安装位置、版本、重复项与停用状态", row.ID, strings.TrimSpace(dep.ID+" "+dep.Version))
			}
		}
	}
	return nil
}

// A historical version may declare different requirements from this batch.
func checkStoredRequirements(base *os.Root, path string, c component, items []found) error {
	dir, err := workspacefs.OpenExistingDirectory(base, path)
	if err != nil {
		return err
	}
	defer dir.Close()
	item, ok := readDeclaration(dir, path)
	if !ok || item.ID != c.ID || item.kind != c.Kind || item.problem != "" {
		return fmt.Errorf("无法核对 %s 的历史清单", c.ID)
	}
	c.Dependencies, c.Version = item.Required, item.Version
	return checkRequired([]component{c}, items)
}

// Empty version means the capability will no longer be available.
func checkVersionImpact(items []found, id, version string) error {
	var blocked []string
	for _, item := range items {
		if item.ID == "" || item.ID == id {
			continue
		}
		for i, list := range [][]json.RawMessage{item.Required, item.Optional} {
			deps, err := parseDependencies(list, item.path)
			if err != nil {
				return err
			}
			for _, dep := range deps {
				if dep.ID != id || version != "" && pluginhost.DependencyCompatible(dep.Version, version) {
					continue
				}
				cause := "将不可用"
				if version != "" {
					cause = "目标版本 " + version + " 不符合现有要求"
				}
				name := strings.TrimSpace(id + " " + dep.Version)
				if i == 0 {
					blocked = append(blocked, fmt.Sprintf("%s 需要 %s（%s）", item.path, name, cause))
					continue
				}
				fmt.Printf("%s 的可选能力 %s %s，其余功能可继续使用。\n", item.path, name, cause)
			}
		}
	}
	if len(blocked) > 0 {
		return fmt.Errorf("未切换，请先处理必需依赖。%s", strings.Join(blocked, "、"))
	}
	return nil
}

func previewImpact(dest string, c component, action string) error {
	base, err := workspacefs.OpenPath(dest)
	if err != nil {
		return err
	}
	defer base.Close()
	items, err := dependencyInventory(base, c.ID)
	if err != nil {
		return err
	}
	var version string
	switch action {
	case "update":
		version = c.Version
	case "restore", "rollback":
		dir, e := workspacefs.OpenExistingDirectory(base, filepath.Join(historyRoot, c.ID))
		if e != nil {
			return e
		}
		defer dir.Close()
		j, e := readJournal(dir, c.ID)
		if e != nil {
			return e
		}
		if action == "restore" && j.Removed != nil {
			version = j.Removed.Tree.Version
		} else if action == "rollback" && len(j.Backups) > 0 {
			version = j.Backups[len(j.Backups)-1].Tree.Version
		} else {
			return fmt.Errorf("未找到 %s 可用的恢复版本", c.ID)
		}
	case "remove", "unregister", "disable":
	default:
		return nil
	}
	err = checkVersionImpact(items, c.ID, version)
	if err != nil && action == "disable" {
		fmt.Println("停用后部分组件可能不可用。", err)
		return nil
	}
	return err
}
