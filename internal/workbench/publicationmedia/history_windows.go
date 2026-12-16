package publicationmedia

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbenchlink"
	"wechat-bot/internal/workspacefs"
)

var hashPattern = regexp.MustCompile("^[a-f0-9]{64}$")

type publicationLease struct {
	root   *os.Root
	path   string
	unlock func()
	prior  apphost.PublicationMatch
}

func (l *publicationLease) Close() {
	if l.unlock != nil {
		l.unlock()
		l.unlock = nil
	}
	l.root.Close()
}
func (l *publicationLease) Match() apphost.PublicationMatch { return l.prior }
func (l *publicationLease) Record(accepted bool) error {
	if l.unlock == nil {
		return apphost.ErrPublicationHistory
	}
	m := apphost.PublicationMatch{Version: rand.Text(), Accepted: accepted}
	raw, e := json.Marshal(m)
	if e != nil {
		return e
	}
	sealed, e := workbenchlink.Protect(l.path, raw, true)
	if e != nil || hostfile.WritePrivate(l.path, sealed) != nil {
		return apphost.ErrPublicationHistory
	}
	l.prior = m
	return nil
}

// One Windows user, one verified creator identity and the exact file bytes.
// Different logins, titles, private databases and task IDs do not split this lock.
func PublicationLocker(base, app string) apphost.PublicationLocker {
	return func(identity, digest string) (apphost.PublicationLease, error) {
		if (app != "bilibili" && app != "douyin") || !filepath.IsAbs(base) || !hashPattern.MatchString(identity) || !hashPattern.MatchString(digest) {
			return nil, apphost.ErrPublicationHistory
		}
		dir := filepath.Join(base, "AgentHome", "Workbenches", app, "PublicationHistory")
		root, e := workspacefs.EnsurePath(dir)
		if e != nil {
			return nil, e
		}
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(identity+"/"+digest)))
		name := key + ".bin"
		l := &publicationLease{root: root, path: filepath.Join(dir, name)}
		l.unlock, e = hostfile.TryLock(filepath.Join(dir, key+".lock"))
		if e != nil {
			root.Close()
			return nil, e
		}
		info, e := root.Lstat(name)
		if errors.Is(e, os.ErrNotExist) {
			return l, nil
		}
		if e == nil && info.Mode().IsRegular() && info.Size() <= 8192 {
			if sealed, e := root.ReadFile(name); e == nil {
				if raw, e := workbenchlink.Protect(l.path, sealed, false); e == nil && json.Unmarshal(raw, &l.prior) == nil && l.prior.Version != "" {
					return l, nil
				}
			}
		}
		l.Close()
		return nil, apphost.ErrPublicationHistory
	}
}
