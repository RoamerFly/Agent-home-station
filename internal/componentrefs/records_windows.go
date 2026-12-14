package componentrefs

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/winprivate"
	"wechat-bot/internal/workspacefs"
)

const filename = ".component-links.dat"

var invalid = errors.New("组件登记不可读。若已移动组合，请用原 Windows 账号在安装助手选择 14 恢复登记")
var identifier = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func valid(entries Entries) bool {
	if entries == nil {
		return false
	}
	for id, e := range entries {
		if !identifier.MatchString(id) {
			return false
		}
		if e.Directory == "" {
			if !e.Disabled || e.Manifest != "" || e.Python != "" {
				return false
			}
			continue
		}
		if !filepath.IsAbs(e.Directory) || filepath.Clean(e.Directory) != e.Directory || len(filepath.VolumeName(e.Directory)) != 2 || !digest.MatchString(e.Manifest) || (e.Python != "" && !digest.MatchString(e.Python)) {
			return false
		}
	}
	return true
}

func purpose(path string) string {
	return "component-links/v1/" + strings.ToLower(filepath.Clean(path))
}
func read(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !info.Mode().IsRegular() || !ok || attrs.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, invalid
	}
	f, err := workspacefs.OpenRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil || len(b) > 4<<20 {
		return nil, invalid
	}
	return b, nil
}
func Load(root *os.Root) (Entries, error) {
	b, err := read(root, filename)
	if os.IsNotExist(err) {
		return Entries{}, nil
	}
	if err != nil {
		return nil, invalid
	}
	return decode(root.Name(), b)
}

func decode(path string, b []byte) (Entries, error) {
	raw, err := winprivate.Protect(purpose(path), b, false)
	var entries Entries
	if err != nil || strictjson.DecodeKnownFields(raw, &entries) != nil || !valid(entries) {
		return nil, invalid
	}
	return entries, nil
}

// Lock serializes program placement with changes to external registrations.
func Lock(root *os.Root) (func(), error) {
	unlock, err := hostfile.TryLock(filepath.Join(root.Name(), filename+".lock"))
	if err != nil {
		return nil, errors.New("组件登记正在使用或不可写")
	}
	return unlock, nil
}
func Edit(root *os.Root, fn func(Entries) error) error {
	unlock, err := Lock(root)
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := Load(root)
	if err != nil {
		return err
	}
	if err = fn(entries); err != nil {
		return err
	}
	if !valid(entries) {
		return errors.New("组件登记无效，请使用本机同批程序目录")
	}
	if len(entries) == 0 {
		if err = root.Remove(filename); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	sealed, err := seal(root, entries)
	if err != nil {
		return err
	}
	return hostfile.WritePrivate(filepath.Join(root.Name(), filename), sealed)
}

func seal(root *os.Root, entries Entries) ([]byte, error) {
	raw, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	sealed, err := winprivate.Protect(purpose(root.Name()), raw, true)
	if err != nil || len(sealed) > 4<<20 {
		return nil, invalid
	}
	return sealed, nil
}

// RebindMoved only touches the records already present in the destination.
// Verify both groups before writing either. Each private replacement is
// atomic and a retry skips groups already bound to their new location.
func RebindMoved(oldBase string, groups []*os.Root, verify func(string, Entries) error) (int, error) {
	type pending struct {
		path string
		data []byte
	}
	var writes []pending
	count := 0
	for _, root := range groups {
		group := filepath.Base(filepath.Clean(root.Name()))
		if group != "publictools" && group != "applications" {
			return 0, invalid
		}
		path := filepath.Join(root.Name(), filename)
		unlock, err := hostfile.TryLock(path + ".lock")
		if err != nil {
			return 0, errors.New("组件登记正在使用，请关闭相关程序后重试")
		}
		defer unlock()
		b, err := read(root, filename)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return 0, invalid
		}
		if _, err = decode(root.Name(), b); err == nil {
			continue
		}
		entries, err := decode(filepath.Join(oldBase, group), b)
		if err != nil {
			return 0, errors.New("无法核对原位置。请检查旧组合的完整路径、Windows 账号和登记文件")
		}
		if err = verify(group, entries); err != nil {
			return 0, err
		}
		if !valid(entries) {
			return 0, invalid
		}
		sealed, err := seal(root, entries)
		if err != nil {
			return 0, err
		}
		writes = append(writes, pending{path, sealed})
		count += len(entries)
	}
	for _, w := range writes {
		if err := hostfile.WritePrivate(w.path, w.data); err != nil {
			return 0, errors.New("登记写入未完成，请保留现有目录并使用同一旧路径重试")
		}
	}
	return count, nil
}

// Open checks both indexes before consumers verify the individual program
// files. A moved, replaced or unmounted folder must never fall back by name.
func (e Entry) Open(descriptor string) (*os.Root, error) {
	if e.Directory == "" || (descriptor != "plugin.json" && descriptor != "app.json") {
		return nil, invalid
	}
	root, err := workspacefs.OpenPath(e.Directory)
	if err != nil {
		return nil, invalid
	}
	b, err := read(root, descriptor)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != e.Manifest {
		root.Close()
		return nil, invalid
	}
	if e.Python != "" {
		py, err := workspacefs.OpenExistingDirectory(root, filepath.Join("runtime", "python"))
		if err != nil {
			root.Close()
			return nil, invalid
		}
		b, err = read(py, "runtime-manifest.json")
		py.Close()
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != e.Python {
			root.Close()
			return nil, invalid
		}
	}
	return root, nil
}
