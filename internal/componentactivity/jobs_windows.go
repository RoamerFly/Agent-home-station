// Package componentactivity records only opaque job identifiers, never
// credentials, service URLs, account names or task payloads.
package componentactivity

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

var unavailable = errors.New("无法核对后台任务，请检查当前用户的本机任务目录")

func Supported(id string) bool { return id == "external-tools" || id == "comfyui" || id == "yue" }

func directory(program string) (string, error) {
	if !filepath.IsAbs(program) {
		return "", unavailable
	}
	base, e := os.UserCacheDir()
	if e != nil {
		return "", unavailable
	}
	key := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(program))))
	return filepath.Join(base, "AgentHome", "Connections", "ComponentJobs", fmt.Sprintf("%x", key)), nil
}

// Lock serializes the short pre-submit check with program replacement.
// The network operation runs outside the lock.
func Lock(program string) (func(), error) {
	dir, e := directory(program)
	if e != nil {
		return nil, e
	}
	root, e := workspacefs.EnsurePath(dir)
	if e != nil {
		return nil, unavailable
	}
	defer root.Close()
	release, e := hostfile.Lock(filepath.Join(dir, "switch.lock"))
	if e != nil {
		return nil, unavailable
	}
	return release, nil
}

func Pending(program string) (int, error) { ids, e := Tickets(program); return len(ids), e }

func Tickets(program string) ([]string, error) {
	dir, e := directory(program)
	if e != nil {
		return nil, e
	}
	root, e := workspacefs.OpenPath(dir)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, unavailable
	}
	defer root.Close()
	f, e := root.Open(".")
	if e != nil {
		return nil, unavailable
	}
	defer f.Close()
	names, e := f.Readdirnames(-1)
	if e != nil {
		return nil, unavailable
	}
	var n []string
	for _, name := range names {
		if strings.HasSuffix(name, ".pending") {
			id := strings.TrimSuffix(name, ".pending")
			if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
				return nil, unavailable
			}
			n = append(n, id)
		}
	}
	return n, nil
}

func Set(program, binding, task string, pending bool) error {
	release, err := Lock(program)
	if err != nil {
		return err
	}
	defer release()
	return setLocked(program, binding, task, pending)
}

// RestorePending is called under the switch lock while reading the original
// ledger. A manual review survives subsequent reads of an old pending receipt.
func RestorePending(program, binding, task string) error {
	dir, err := directory(program)
	if err != nil {
		return err
	}
	root, err := workspacefs.OpenPath(dir)
	if err != nil {
		return unavailable
	}
	defer root.Close()
	if _, err = root.Lstat(ticket(binding, task) + ".reviewed"); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return unavailable
	}
	return setLocked(program, binding, task, true)
}

func setLocked(program, binding, task string, pending bool) error {
	if binding == "" || task == "" {
		return unavailable
	}
	dir, e := directory(program)
	if e != nil {
		return e
	}
	root, e := workspacefs.EnsurePath(dir)
	if e != nil {
		return unavailable
	}
	defer root.Close()
	name := ticket(binding, task) + ".pending"
	if pending {
		f, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsExist(e) {
			return nil
		}
		if e != nil {
			return unavailable
		}
		return f.Close()
	}
	if e = root.Remove(name); e != nil && !os.IsNotExist(e) {
		return unavailable
	}
	return nil
}

func ticket(binding, task string) string {
	sum := sha256.Sum256([]byte(binding + "\x00" + task))
	if len(task) == 24 && strings.Trim(task, "0123456789abcdef") == "" {
		return task + fmt.Sprintf("%x", sum[:20])
	}
	return fmt.Sprintf("%x", sum)
}

// Reserve publishes a barrier before the first request can leave the host.
func Reserve(program, binding, task string, validate func() error) (func(), error) {
	release, e := Lock(program)
	if e != nil {
		return nil, e
	}
	defer release()
	if e = validate(); e != nil {
		return nil, e
	}
	dir, e := directory(program)
	if e != nil {
		return nil, e
	}
	done, e := hostfile.TryLock(filepath.Join(dir, ticket(binding, task)+".lock"))
	if e != nil {
		return nil, unavailable
	}
	if e = setLocked(program, binding, task, true); e != nil {
		done()
		return nil, e
	}
	return done, nil
}

// Archive never changes the application's receipt or claims platform acceptance.
func Archive(program, id string) error {
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return unavailable
	}
	release, e := Lock(program)
	if e != nil {
		return e
	}
	defer release()
	dir, e := directory(program)
	if e != nil {
		return e
	}
	done, e := hostfile.TryLock(filepath.Join(dir, id+".lock"))
	if e != nil {
		return errors.New("任务提交中，暂不能归档")
	}
	defer done()
	root, e := workspacefs.OpenPath(dir)
	if e != nil {
		return unavailable
	}
	defer root.Close()
	return root.Rename(id+".pending", id+".reviewed")
}
