// Package assistant stores private workbench settings and local editable replies.
// It has no station configuration, memory or application login dependencies.
package assistant

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbenchlink"
	"wechat-bot/internal/workspacefs"
)

type Store struct {
	comfy          atomic.Pointer[comfyGrant]
	public         atomic.Pointer[publicGrant]
	externalReview atomic.Pointer[externalReview]
	dir, base, app string
	ProjectTools   string
	ActiveAccount  func() (string, error)
	ModelSaved     func()
}

// Retire requests and station retries before an account transition.
func (s *Store) ChangeAccount() error {
	var cfg settings
	return s.record("model.bin", &cfg, func() error {
		if cfg.Revision != "" {
			cfg.Revision = rand.Text()
		}
		return nil
	})
}
func (s *Store) allowed(t Target) bool {
	if t.Account == "" {
		return t.Scope != "account"
	}
	if s.ActiveAccount == nil || t.Scope != "account" {
		return false
	}
	mid, e := s.ActiveAccount()
	return e == nil && mid == t.Account
}

func New(base, app string) *Store {
	return &Store{base: base, app: app, dir: filepath.Join(base, "AgentHome", "Workbenches", app, "Private")}
}

var errStorage = errors.New("无法读取或保存工作台私有数据，请检查当前 Windows 用户和数据目录")
var errConflict = errors.New("内容已在其他窗口更新，请重新打开后核对")
var errChanged = errors.New("AI 配置已经变化，请重新打开设置核对后再生成")

// Always read the last durable revision while holding the cross-process lock.
// Keep network I/O outside the lock, including model catalogue probes.
func (s *Store) record(name string, out any, update func() error) error {
	return s.withState(func(dir *os.Root) error { return s.recordLocked(dir, name, out, update) })
}

func (s *Store) withState(fn func(*os.Root) error) error {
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
	return fn(dir)
}

// recordLocked is only used under this store's state.lock.
func (s *Store) recordLocked(dir *os.Root, name string, out any, update func() error) error {
	path := filepath.Join(s.dir, name)
	if st, e := dir.Lstat(name); e == nil {
		if !st.Mode().IsRegular() {
			return errStorage
		}
		enc, e := dir.ReadFile(name)
		if e != nil {
			return errStorage
		}
		raw, e := workbenchlink.Protect(path, enc, false)
		if e != nil || json.Unmarshal(raw, out) != nil {
			return errStorage
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return errStorage
	}
	if update == nil {
		return nil
	}
	stationRevision := func() string {
		if v, ok := out.(*settings); ok && v.Source == "station" {
			return v.Revision
		}
		return ""
	}
	previous := stationRevision()
	if e := update(); e != nil {
		return e
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return errStorage
	}
	enc, e := workbenchlink.Protect(path, raw, true)
	if e != nil {
		return errStorage
	}
	// Retire the old permission before publishing a new configuration.
	next := stationRevision()
	if next != previous && workbenchlink.BindFor(s.base, s.app, next) != nil {
		return errStorage
	}
	if hostfile.WritePrivate(path, enc) != nil {
		if next != previous {
			_ = workbenchlink.BindFor(s.base, s.app, previous)
		}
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
	if !s.allowed(target) {
		return d, errChanged
	}
	var update func() error
	if input != nil {
		if err := s.rememberDraft(target); err != nil {
			return Draft{}, err
		}
		update = func() error {
			if input.Revision != d.Revision {
				return errConflict
			}
			d = Draft{Revision: rand.Text(), Text: input.Text}
			return nil
		}
	}
	err := s.record("draft-"+target.digest()+".bin", &d, update)
	if !s.allowed(target) {
		return Draft{}, errChanged
	}
	return d, err
}
