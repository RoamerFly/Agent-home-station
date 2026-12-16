package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/workspacefs"
)

type snapshot struct {
	Digest   string `json:"sha256"`
	Revision string `json:"revision"`
	Version  string `json:"version"`
}

func decodeManifest(root *os.Root, name string, out any) (string, error) {
	parent, err := workspacefs.OpenExistingDirectory(root, filepath.Dir(name))
	if err != nil {
		return "", err
	}
	defer parent.Close()
	f, err := regular(parent, filepath.Base(name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4<<20+1))
	if err != nil || len(b) > 4<<20 {
		return "", errors.New("清单读取失败")
	}
	if _, err = strictjson.Decode(b); err != nil {
		return "", err
	}
	if err = json.Unmarshal(b, out); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

// Fingerprint an existing preview without accepting it as a source for
// installation. Only self-contained, unmodified program trees may move.
func snapshotAt(base *os.Root, rel string, c component) (snapshot, error) {
	var zero snapshot
	root, err := workspacefs.OpenExistingDirectory(base, rel)
	if err != nil {
		return zero, err
	}
	defer root.Close()
	descriptor := "plugin.json"
	if c.Kind == "application" {
		descriptor = "app.json"
	}
	var doc struct {
		declaration
		Channel  string            `json:"release_channel"`
		Modified bool              `json:"source_modified"`
		Files    map[string]string `json:"files"`
	}
	hash, err := decodeManifest(root, descriptor, &doc)
	if err != nil || doc.ID != c.ID || doc.Channel != "development-preview" || doc.Modified || doc.Protocol != c.Protocol || doc.Standalone.Entrypoint != c.Entrypoint || !safeVersion.MatchString(doc.Version) || !revisionPattern.MatchString(doc.Revision) || doc.Files[c.Entrypoint] == "" {
		return zero, errors.New("请选择协议和入口匹配的独立预览组件。其他来源请保留原目录，在新位置安装")
	}
	files := doc.Files
	files[descriptor] = hash
	const marker = "runtime/python/runtime-manifest.json"
	if _, e := root.Lstat(filepath.FromSlash(marker)); e == nil {
		var runtime struct {
			Files map[string]string `json:"files"`
		}
		digest, e := decodeManifest(root, filepath.FromSlash(marker), &runtime)
		if e != nil || len(runtime.Files) == 0 {
			return zero, errors.New("随包环境清单不可用")
		}
		files[marker] = digest
		for name, h := range runtime.Files {
			files["runtime/python/"+name] = h
		}
	} else if !os.IsNotExist(e) {
		return zero, e
	}
	allowedDirs := map[string]bool{}
	for name := range files {
		if !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:") || filepath.ToSlash(filepath.Clean(name)) != name || name == "." {
			return zero, errors.New("程序清单中的路径无效")
		}
		for d := filepath.Dir(filepath.FromSlash(name)); d != "."; d = filepath.Dir(d) {
			allowedDirs[filepath.ToSlash(d)] = true
		}
	}
	if err = checkTree(root, "", files, allowedDirs); err != nil {
		return zero, err
	}
	raw, err := json.Marshal(files)
	if err != nil {
		return zero, err
	}
	sum := sha256.Sum256(raw)
	return snapshot{hex.EncodeToString(sum[:]), doc.Revision, doc.Version}, nil
}

var revisionPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

func checkTree(root *os.Root, prefix string, files map[string]string, dirs map[string]bool) error {
	seen := map[string]bool{}
	var walk func(*os.Root, string) error
	walk = func(dir *os.Root, p string) error {
		list, err := entries(dir)
		if err != nil {
			return err
		}
		for _, file := range list {
			name := file.Name()
			rel := p + name
			if file.IsDir() && dirs[rel] {
				child, err := workspacefs.OpenExistingDirectory(dir, name)
				if err != nil {
					return err
				}
				err = walk(child, rel+"/")
				child.Close()
				if err != nil {
					return err
				}
				continue
			}
			want, ok := files[rel]
			if !ok {
				return fmt.Errorf("目录含未登记的 %s。请先保留个人文件并另选新目录，原目录未替换", rel)
			}
			f, err := regular(dir, name)
			if err != nil {
				return err
			}
			h := sha256.New()
			_, err = io.Copy(h, f)
			f.Close()
			if err != nil || hex.EncodeToString(h.Sum(nil)) != want {
				return fmt.Errorf("%s 与组件清单不一致，停止切换", rel)
			}
			seen[rel] = true
		}
		return nil
	}
	if err := walk(root, prefix); err != nil {
		return err
	}
	if len(seen) != len(files) {
		return errors.New("原组件缺少文件，停止切换")
	}
	return nil
}

// Refuse to swap beneath a live desktop, workbench or local tool. This
// checks executable ownership, not external model queues or remote jobs.
func checkIdle(base string, componentDir string, entry string) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for e := windows.Process32First(snap, &p); ; e = windows.Process32Next(snap, &p) {
		if errors.Is(e, windows.ERROR_NO_MORE_FILES) {
			return nil
		}
		if e != nil {
			return e
		}
		if p.ProcessID == uint32(os.Getpid()) {
			continue
		}
		name := windows.UTF16ToString(p.ExeFile[:])
		switch strings.ToLower(name) {
		case "agenthomestation.exe", "agent-home-station-server.exe", "bilibili.exe", "douyin.exe", "wechat.exe", "wechat-admin.exe", "tool.exe", "externalhost.exe", "readpublic.exe", "python.exe", "pythonw.exe":
		default:
			if !strings.EqualFold(name, entry) {
				continue
			}
		}
		proc, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.ProcessID)
		if errors.Is(e, windows.ERROR_INVALID_PARAMETER) {
			continue
		}
		if e != nil {
			return fmt.Errorf("无法确认 %s 的位置，暂缓切换", name)
		}
		var buf [32768]uint16
		n := uint32(len(buf))
		e = windows.QueryFullProcessImageName(proc, 0, &buf[0], &n)
		if e != nil || n == 0 {
			exited := confirmedExit(proc)
			windows.CloseHandle(proc)
			if exited {
				continue
			}
			return fmt.Errorf("无法确认 %s 的路径，请稍后再试", name)
		}
		windows.CloseHandle(proc)
		abs := windows.UTF16ToString(buf[:n])
		rel, e := filepath.Rel(base, abs)
		if e != nil || !filepath.IsLocal(rel) {
			continue
		}
		rel = strings.ToLower(rel)
		if strings.HasPrefix(rel, strings.ToLower(componentDir)+`\`) || strings.HasPrefix(rel, `applications\`) || strings.HasPrefix(rel, `publictools\`) || strings.HasPrefix(rel, `data\main_setting\runtime\`) || filepath.Base(rel) == rel {
			return fmt.Errorf("%w，本目录中的 %s 仍在运行。请先等待任务结束或在原程序取消，再退出并重试", busyProcess, name)
		}
	}
}

// Check the same handle, never a reopened PID. A short-lived helper may exit
// between the snapshot and path query. Unknown exit status still blocks a swap.
func confirmedExit(proc windows.Handle) bool {
	const stillActive = 259 // Windows STILL_ACTIVE
	var code uint32
	return windows.GetExitCodeProcess(proc, &code) == nil && code != stillActive
}
