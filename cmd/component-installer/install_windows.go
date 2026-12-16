// A build pins the exact compatibility index. Unlisted files are never
// extracted. Nothing in the installation directory is executed or granted.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/workspacefs"
)

var indexSHA256 string // set by build_windows_preview_set.py
const indexName = "组件兼容性.json"

type component struct {
	ReleaseVersion                                               string `json:"release_version"`
	Members                                                      map[string]member
	input                                                        *os.Root
	dataRoots                                                    []string
	taskRoot                                                     string
	verifyStart                                                  bool
	ID, Kind, Name, Archive, Folder, Entrypoint, Version, SHA256 string
	Bytes                                                        int64
	Protocol                                                     int `json:"host_protocol"`
	Requirements                                                 []string
	Dependencies                                                 []json.RawMessage
}

func (c component) displayVersion() string {
	if c.ReleaseVersion != "" {
		return c.ReleaseVersion
	}
	return c.Version
}

type catalog struct {
	ReleaseVersion string `json:"release_version"`
	Revision       string `json:"source_revision"`
	Platform       string
	Components     []component
}

func readPinned(root *os.Root, name string, size int64, want string) ([]byte, error) {
	if name == "" || !filepath.IsLocal(name) || name != filepath.Base(name) || strings.Contains(name, ":") || size <= 0 || size == math.MaxInt64 {
		return nil, errors.New("无效的分包信息")
	}
	f, err := regular(root, name)
	if err != nil {
		return nil, fmt.Errorf("请把 %s 放在安装助手旁边", name)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil || int64(len(b)) > size || fmt.Sprintf("%x", sha256.Sum256(b)) != want {
		return nil, fmt.Errorf("%s 校验失败，请使用同批原文件", name)
	}
	return b, nil
}
func load(root *os.Root) (catalog, error) {
	var c catalog
	if len(indexSHA256) != 64 {
		return c, errors.New("安装助手未绑定分包清单")
	}
	data, err := readPinned(root, indexName, 4<<20, indexSHA256)
	if err != nil {
		return c, err
	}
	if json.Unmarshal(data, &c) != nil || len(c.Revision) != 40 || c.Platform != "windows-amd64" || len(c.Components) == 0 {
		return c, errors.New("分包清单不适用")
	}
	seen := map[string]bool{}
	for _, r := range c.Components {
		if r.ReleaseVersion != c.ReleaseVersion {
			return c, errors.New("组件发布版本与安装助手清单不一致")
		}
		if seen[r.ID] || !filepath.IsLocal(r.ID) || filepath.Base(r.ID) != r.ID || strings.ContainsAny(r.ID, ":. ") || r.Protocol != 1 || filepath.Base(r.Entrypoint) != r.Entrypoint || !strings.HasSuffix(r.Entrypoint, ".exe") {
			return c, errors.New("组件标识、入口或协议不兼容")
		}
		seen[r.ID] = true
		if r.Kind == "station" && r.ID == "agent-home-station" && r.Folder == "AgentHomeStation" {
			continue
		}
		if r.Kind == "application" && r.Folder == "applications/"+r.ID || r.Kind == "tool" && r.Folder == "publictools/"+r.ID {
			continue
		}
		return c, errors.New("组件目录不匹配")
	}
	return c, nil
}

func unpack(source, stage *os.Root, c component, add bool) error {
	if c.input != nil {
		dest, err := workspacefs.EnsureDirectory(stage, c.prefix(add))
		if err != nil {
			return err
		}
		defer dest.Close()
		return copyMembers(c.input, dest, c)
	}
	raw, err := readPinned(source, c.Archive, c.Bytes, c.SHA256)
	if err != nil {
		return err
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return fmt.Errorf("%s 压缩包损坏", c.Name)
	}
	top := c.ID
	prefix := c.prefix(add)
	descriptor := "plugin.json"
	if c.Kind == "station" {
		top = c.Folder
		descriptor = "manifest.json"
	}
	if c.Kind == "application" {
		descriptor = "app.json"
	}
	var need uint64
	for _, file := range reader.File {
		if file.UncompressedSize64 > math.MaxInt64-need {
			return errors.New("解压大小无效")
		}
		need += file.UncompressedSize64
	}
	if err = space(stage, need); err != nil {
		return err
	}
	for _, file := range reader.File {
		name := strings.TrimSuffix(file.Name, "/")
		if name == top && file.FileInfo().IsDir() {
			continue
		}
		rel, ok := strings.CutPrefix(name, top+"/")
		if !ok || strings.ContainsAny(rel, "\\:") || !filepath.IsLocal(rel) || filepath.ToSlash(filepath.Clean(rel)) != rel || rel == "." || file.Mode()&os.ModeSymlink != 0 {
			return errors.New("压缩包目录无效")
		}
		dest := filepath.Join(prefix, filepath.FromSlash(rel))
		if file.FileInfo().IsDir() {
			if err = stage.MkdirAll(dest, 0755); err != nil {
				return err
			}
			continue
		}
		if !file.Mode().IsRegular() {
			return errors.New("仅支持普通文件")
		}
		if err = stage.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		in, err := file.Open()
		if err != nil {
			return err
		}
		out, err := stage.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			in.Close()
			return err
		}
		n, copyErr := io.Copy(out, in)
		if err = errors.Join(copyErr, out.Close(), in.Close()); err != nil || uint64(n) != file.UncompressedSize64 {
			return fmt.Errorf("%s 解压失败，请核对磁盘空间或重新下载", c.Name)
		}
	}
	for _, entry := range []string{descriptor, c.Entrypoint} {
		f, err := workspacefs.OpenRegular(stage, filepath.Join(prefix, entry))
		if err != nil {
			return fmt.Errorf("%s 缺少 %s", c.Name, entry)
		}
		f.Close()
	}
	return nil
}

// New installs switch the whole tree at once. An addition only publishes a
// single new folder, never replaces an installed version, and never runs it.
func install(source *os.Root, dest string, rows []component, add bool) error {
	if len(rows) == 0 || dest == "" {
		return errors.New("请选择组件和目标位置")
	}
	target, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if add {
		if len(rows) != 1 || rows[0].Kind == "station" {
			return errors.New("补装每次只选一个工作台或工具")
		}
		base, err := workspacefs.OpenPath(target)
		if err != nil {
			return errors.New("补装请选择已有根目录")
		}
		defer base.Close()
		validRoot := false
		for _, name := range []string{"applications", "publictools"} {
			if child, e := workspacefs.OpenExistingDirectory(base, name); e == nil {
				child.Close()
				validRoot = true
			}
		}
		if launcher, e := workspacefs.OpenRegular(base, "AgentHomeStation.exe"); e == nil {
			launcher.Close()
			validRoot = true
		}
		if !validRoot {
			return errors.New("未找到工作站或组件根目录，请选择 applications 或 publictools 的上一级")
		}
		group := filepath.Dir(filepath.FromSlash(rows[0].Folder))
		parent, err := workspacefs.EnsureDirectory(base, group)
		if err != nil {
			return err
		}
		defer parent.Close()
		unlock, err := componentrefs.Lock(parent)
		if err != nil {
			return err
		}
		defer unlock()
		if h, e := workspacefs.OpenExistingDirectory(base, historyPath(rows[0], "")); e == nil {
			j, readErr := readJournal(h, rows[0].ID)
			h.Close()
			if readErr != nil || j.Pending != nil || j.Removed != nil {
				return errors.New("此组件有待恢复记录，请用检查目录查看，未重新安装")
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		installed, err := dependencyInventory(base, rows[0].ID)
		if err != nil {
			return err
		}
		if child, e := workspacefs.OpenExistingDirectory(base, rows[0].ID); e == nil {
			if item, ok := readDeclaration(child, rows[0].ID); ok {
				installed = append(installed, item)
			}
			child.Close()
		}
		if matches := occurrences(installed, rows[0].ID); len(matches) > 0 {
			return fmt.Errorf("已发现同一组件 %s。请先检查版本或目录位置，未重复安装", strings.Join(matches, "、"))
		}
		if err = checkRequired(rows, installed); err != nil {
			return err
		}
		refs, e := componentrefs.Load(parent)
		if e != nil {
			return e
		}
		if refs[rows[0].ID].Directory != "" {
			return errors.New("已登记外部组件，请先解除，未重复安装")
		}
		return stageAndPublish(source, parent, rows[0].ID, rows, true)
	}
	if err = checkRequired(rows, nil); err != nil {
		return err
	}
	parent, err := workspacefs.OpenPath(filepath.Dir(target))
	if err != nil {
		return errors.New("父目录不存在或含有目录联接，请选择已有的普通父目录")
	}
	defer parent.Close()
	return stageAndPublish(source, parent, filepath.Base(target), rows, false)
}

func stageAndPublish(source, parent *os.Root, name string, rows []component, add bool) error {
	if !filepath.IsLocal(name) || name == "." || strings.Contains(name, ":") || strings.TrimRight(name, ". ") != name {
		return errors.New("目标文件夹名称无效")
	}
	if _, err := parent.Lstat(name); !os.IsNotExist(err) {
		return errors.New("目标已存在或不可用。请选择新的文件夹名，原有程序和数据不会被覆盖")
	}
	var token [16]byte
	rand.Read(token[:])
	temp := ".install-" + hex.EncodeToString(token[:])
	if err := parent.Mkdir(temp, 0700); err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			_ = parent.RemoveAll(temp)
		}
	}()
	stage, err := workspacefs.OpenExistingDirectory(parent, temp)
	if err != nil {
		return err
	}
	for _, row := range rows {
		fmt.Println("正在校验和解压", row.Name)
		if err = unpack(source, stage, row, add); err != nil {
			stage.Close()
			return err
		}
	}
	if !add {
		for _, folder := range []string{"applications", "publictools"} {
			if err = stage.MkdirAll(folder, 0755); err != nil {
				stage.Close()
				return err
			}
		}
	}
	if err = stage.Close(); err != nil {
		return err
	}
	// Windows refuses to replace an existing directory on rename.
	if err = parent.Rename(temp, name); err != nil {
		return fmt.Errorf("未能切换目录，请关闭占用程序并检查目标是否存在。%w", err)
	}
	published = true
	return nil
}
