// Package assistant stores private workbench settings and local editable replies.
// It has no station configuration, memory or application login dependencies.
package assistant

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

type Store struct{ dir string }

func New(base, app string) *Store {
	return &Store{dir: filepath.Join(base, "AgentHome", "Workbenches", app, "Private")}
}

var errStorage = errors.New("无法读取或保存工作台私有数据，请检查当前 Windows 用户和数据目录")
var errConflict = errors.New("内容已在其他窗口更新，请重新打开后核对")
var errChanged = errors.New("AI 配置已经变化，请重新打开设置核对后再生成")

// Bind each encrypted record to the current Windows user, app and record ID.
func protect(path string, in []byte, seal bool) ([]byte, error) {
	if len(in) == 0 || uint64(len(in)) > 1<<32-1 {
		return nil, errStorage
	}
	entropy := sha256.Sum256([]byte(path))
	input := windows.DataBlob{Size: uint32(len(in)), Data: &in[0]}
	extra := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&input, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&input, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil || out.Data == nil {
		return nil, errStorage
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(out.Data))))
	return append([]byte(nil), unsafe.Slice(out.Data, int(out.Size))...), nil
}

// Always read the last durable revision while holding the cross-process lock.
// Keep network I/O outside the lock, including model catalogue probes.
func (s *Store) record(name string, out any, update func() error) error {
	dir, err := workspacefs.EnsurePath(s.dir)
	if err != nil {
		return errStorage
	}
	defer dir.Close()
	release, err := hostfile.Lock(filepath.Join(s.dir, "state.lock"))
	if err != nil {
		return errStorage
	}
	defer release()
	path := filepath.Join(s.dir, name)
	if st, e := dir.Lstat(name); e == nil {
		if !st.Mode().IsRegular() {
			return errStorage
		}
		enc, e := dir.ReadFile(name)
		if e != nil {
			return errStorage
		}
		raw, e := protect(path, enc, false)
		if e != nil || json.Unmarshal(raw, out) != nil {
			return errStorage
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return errStorage
	}
	if update == nil {
		return nil
	}
	if e := update(); e != nil {
		return e
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return errStorage
	}
	enc, e := protect(path, raw, true)
	if e != nil || hostfile.WritePrivate(path, enc) != nil {
		return errStorage
	}
	return nil
}

type Draft struct {
	Revision string `json:"revision"`
	Text     string `json:"text"`
}

func (s *Store) draft(target Target, input *Draft) (Draft, error) {
	var d Draft
	id := sha256.Sum256([]byte(target.Scope + "\x00" + target.Work + "\x00" + target.ID))
	var update func() error
	if input != nil {
		update = func() error {
			if input.Revision != d.Revision {
				return errConflict
			}
			d = Draft{Revision: rand.Text(), Text: input.Text}
			return nil
		}
	}
	err := s.record("draft-"+hex.EncodeToString(id[:])+".bin", &d, update)
	return d, err
}
