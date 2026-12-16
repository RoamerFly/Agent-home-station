package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/workspacefs"
)

type member struct {
	Bytes  int64
	SHA256 string
}

func space(stage *os.Root, need uint64) error {
	var available uint64
	path, err := windows.UTF16PtrFromString(stage.Name())
	if err != nil {
		return err
	}
	if windows.GetDiskFreeSpaceEx(path, &available, nil, nil) != nil || available < need {
		return errors.New("目标位置可用空间不足或无法读取")
	}
	return nil
}
func (c component) prefix(add bool) string {
	if add || c.Kind == "station" {
		return "."
	}
	return filepath.FromSlash(c.Folder)
}

// The trusted build index is the only source of allowed relative paths.
// Files added by the owner (accounts, logs, models) are never enumerated.
func copyMembers(input, output *os.Root, c component) error {
	if len(c.Members) == 0 {
		return errors.New("本批清单没有程序文件明细，请改用原 ZIP")
	}
	var need uint64
	var names []string
	for name, m := range c.Members {
		if strings.ContainsAny(name, "\\:") || !filepath.IsLocal(name) || filepath.ToSlash(filepath.Clean(name)) != name || name == "." || m.Bytes < 0 || m.Bytes == math.MaxInt64 || uint64(m.Bytes) > math.MaxInt64-need || len(m.SHA256) != 64 {
			return errors.New("程序文件清单不合法")
		}
		need += uint64(m.Bytes)
		names = append(names, name)
	}
	if output != nil {
		if err := space(output, need); err != nil {
			return err
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err := transfer(input, output, filepath.FromSlash(name), c.Members[name]); err != nil {
			return fmt.Errorf("%s 校验或复制失败，%w", name, err)
		}
	}
	return nil
}
func transfer(input, output *os.Root, name string, m member) error {
	parent, err := workspacefs.OpenExistingDirectory(input, filepath.Dir(name))
	if err != nil {
		return err
	}
	defer parent.Close()
	f, err := regular(parent, filepath.Base(name))
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	var w io.Writer = h
	var out *os.File
	if output != nil {
		dest, err := workspacefs.EnsureDirectory(output, filepath.Dir(name))
		if err != nil {
			return err
		}
		defer dest.Close()
		out, err = dest.OpenFile(filepath.Base(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return err
		}
		w = io.MultiWriter(h, out)
	}
	n, err := io.Copy(w, io.LimitReader(f, m.Bytes+1))
	if out != nil {
		err = errors.Join(err, out.Close())
	}
	if err != nil {
		return err
	}
	if n != m.Bytes || fmt.Sprintf("%x", h.Sum(nil)) != m.SHA256 {
		return errors.New("文件与本批内容不一致")
	}
	return nil
}

func (c catalog) selectSource(path string) (component, *os.Root, error) {
	var empty component
	abs, err := filepath.Abs(path)
	if err != nil {
		return empty, nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil || link(info) {
		return empty, nil, errors.New("请选同批 ZIP 或已解压的普通程序目录")
	}
	if info.IsDir() {
		root, err := workspacefs.OpenPath(abs)
		if err != nil {
			return empty, nil, err
		}
		item, ok := readDeclaration(root, ".")
		if !ok {
			if _, err = root.Lstat("manifest.json"); err == nil {
				item.ID = "agent-home-station"
				item.kind = "station"
				ok = true
			}
		}
		if !ok || item.problem != "" {
			root.Close()
			return empty, nil, errors.New("请选含 app.json、plugin.json 或工作站 manifest.json 的那一层目录")
		}
		row, ok := c.lookup(item.ID)
		if !ok || row.Kind != item.kind || row.Kind != "station" && (row.Version != item.Version || item.Revision != c.Revision) {
			root.Close()
			return empty, nil, errors.New("该程序不属于本批，请使用对应批次的助手和清单")
		}
		row.input = root
		return row, root, nil
	}
	if !strings.EqualFold(filepath.Ext(abs), ".zip") {
		return empty, nil, errors.New("请选择 ZIP 或程序目录")
	}
	root, err := workspacefs.OpenPath(filepath.Dir(abs))
	if err != nil {
		return empty, nil, err
	}
	name := filepath.Base(abs)
	// Size and digest identify renamed downloads. Extraction verifies the bytes
	// again from the same directory, including when the path has since changed.
	for _, row := range c.Components {
		if row.Bytes != info.Size() {
			continue
		}
		if _, e := readPinned(root, name, row.Bytes, row.SHA256); e == nil {
			row.Archive = name
			return row, root, nil
		}
	}
	root.Close()
	return empty, nil, errors.New("此压缩包不属于本批或已损坏，请重新选择")
}
