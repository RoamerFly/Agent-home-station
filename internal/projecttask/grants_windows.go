package projecttask

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

const grantFile = "project-grants.json"

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

type selectedRoot struct {
	Path     string              `json:"path"`
	Identity string              `json:"identity"`
	Allow    []string            `json:"allow"`
	Sessions map[string][]string `json:"sessions,omitempty"`
}
type registry struct {
	Revision string                  `json:"revision"`
	Roots    map[string]selectedRoot `json:"roots"`
}

// Access is supplied by the local launcher, never by a request body.
// Caller + Session partition a local delegation; they are not a platform login.
type Access struct{ State, Caller, Session string }

func (a Access) scope() (string, error) {
	switch a.Caller {
	case "local-owner":
		if a.Session == "" {
			return "local-owner", nil
		}
	case "bilibili", "douyin", "wechat", "station":
		if idPattern.MatchString(a.Session) {
			return a.Caller + "-" + sumJSON(a.Session), nil
		}
	}
	return "", tooltask.ErrDenied
}
func sumJSON(v any) string {
	data, _ := json.Marshal(v)
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
func validOps(ops []string) bool {
	if len(ops) == 0 {
		return false
	}
	known := []string{"list", "read", "search", "mkdir", "create", "edit", "delete", "restore", "delete_file", "restore_file", "delete_directory", "restore_directory", "recursive", "permanent", "permanent_file", "permanent_directory", "permanent_recursive", "rename", "move", "execute", "station_execute", "copy_file", "rename_file", "move_file", "copy_directory", "rename_directory", "move_directory"}
	for i, op := range ops {
		if !slices.Contains(known, op) || slices.Contains(ops[:i], op) {
			return false
		}
	}
	return true
}
func localPath(path string) bool {
	volume := filepath.VolumeName(path)
	return len(volume) == 2 && volume[1] == ':' && filepath.IsAbs(path) && filepath.Clean(path) == path && len(path) > 3 && !strings.Contains(path[2:], ":")
}
func overlaps(a, b string) bool {
	a, b = strings.ToUpper(a)+string(os.PathSeparator), strings.ToUpper(b)+string(os.PathSeparator)
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// Match the opened object, including its long name. Short aliases must not
// provide another name for a private path. Hard-linked files are not inputs.
func identity(f *os.File, path string) (string, error) {
	h := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 && info.NumberOfLinks != 1 {
		return "", tooltask.ErrDenied
	}
	buf := make([]uint16, 512)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err == nil && n >= uint32(len(buf)) && n <= 32768 {
		buf = make([]uint16, n+1)
		n, err = windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	}
	if err != nil || n == 0 || n >= uint32(len(buf)) || !strings.EqualFold(strings.TrimPrefix(windows.UTF16ToString(buf[:n]), `\\?\`), path) {
		return "", tooltask.ErrDenied
	}
	return sumJSON([]any{path, info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime}), nil
}
func rootIdentity(path string) (string, error) {
	root, err := workspacefs.OpenPath(path)
	if err != nil {
		return "", tooltask.ErrDenied
	}
	defer root.Close()
	f, err := workspacefs.OpenDirectory(root, ".")
	if err != nil {
		return "", tooltask.ErrDenied
	}
	defer f.Close()
	return identity(f, path)
}

func (a Access) statePath() (string, error) {
	if a.State == "" {
		return "", tooltask.ErrInvalid
	}
	state, err := filepath.Abs(a.State)
	if err != nil || !localPath(state) {
		return "", tooltask.ErrInvalid
	}
	return state, nil
}

// The same lock covers grant updates and the final check before publishing.
// Never hold it across file enumeration or reading a large file.
func (a Access) withRegistry(create bool, fn func(string, registry) error) error {
	state, err := a.statePath()
	if err != nil {
		return err
	}
	open := workspacefs.OpenPath
	if create {
		open = workspacefs.EnsurePath
	}
	root, err := open(state)
	if err != nil {
		return tooltask.ErrDenied
	}
	defer root.Close()
	if _, err = rootIdentity(state); err != nil {
		return err
	}
	path := filepath.Join(state, grantFile)
	unlock, err := hostfile.Lock(path + ".lock")
	if err != nil {
		return tooltask.ErrDenied
	}
	defer unlock()
	var r registry
	st, err := root.Lstat(grantFile)
	if errors.Is(err, os.ErrNotExist) && create {
		r.Roots = make(map[string]selectedRoot)
	} else {
		if err != nil || !st.Mode().IsRegular() {
			return tooltask.ErrDenied
		}
		f, err := workspacefs.OpenRegular(root, grantFile)
		if err != nil {
			return tooltask.ErrDenied
		}
		if _, err := identity(f, path); err != nil {
			f.Close()
			return err
		}
		data, readErr := io.ReadAll(f)
		f.Close()
		if readErr != nil || tooltask.Decode(data, &r) != nil || r.Roots == nil || r.Revision == "" {
			return tooltask.ErrDenied
		}
	}
	return fn(state, r)
}

// Change is exclusively an owner CLI operation. Replacing a root never
// transfers its prior delegations to a different directory.
func (a Access) Change(id, path string, ops []string, revoke bool) error {
	scope, err := a.scope()
	if err != nil {
		return err
	}
	if !idPattern.MatchString(id) || revoke && (path != "" || len(ops) != 0) || !revoke && !validOps(ops) {
		return tooltask.ErrInvalid
	}
	owner := scope == "local-owner"
	var fingerprint string
	if owner && !revoke {
		state, err := a.statePath()
		if err != nil || path == "" {
			return tooltask.ErrInvalid
		}
		path, err = filepath.Abs(path)
		if err != nil || !localPath(path) || overlaps(path, state) || !publicPath(path[3:]) {
			return tooltask.ErrDenied
		}
		fingerprint, err = rootIdentity(path)
		if err != nil {
			return err
		}
	} else if path != "" {
		return tooltask.ErrInvalid
	}
	return a.withRegistry(owner && !revoke, func(state string, r registry) error {
		existing, found := r.Roots[id]
		for other, root := range r.Roots {
			if other != id && (strings.EqualFold(other, id) || path != "" && overlaps(path, root.Path)) {
				return tooltask.ErrDenied
			}
		}
		switch {
		case revoke && !found:
			return tooltask.ErrDenied
		case owner && revoke:
			delete(r.Roots, id)
		case owner:
			if !found || existing.Identity != fingerprint {
				existing = selectedRoot{Path: path, Identity: fingerprint}
			}
			// Removing a right also withdraws it from every existing session.
			for key, delegated := range existing.Sessions {
				kept := slices.DeleteFunc(delegated, func(op string) bool { return !slices.Contains(ops, op) })
				if len(kept) == 0 {
					delete(existing.Sessions, key)
				} else {
					existing.Sessions[key] = kept
				}
			}
			existing.Allow = ops
			r.Roots[id] = existing
		default:
			if !found {
				return tooltask.ErrDenied
			}
			if revoke {
				delete(existing.Sessions, scope)
			} else {
				if existing.Sessions == nil {
					existing.Sessions = map[string][]string{}
				}
				for _, op := range ops {
					if !slices.Contains(existing.Allow, op) {
						return tooltask.ErrDenied
					}
				}
				existing.Sessions[scope] = ops
			}
			r.Roots[id] = existing
		}
		r.Revision = rand.Text()
		data, err := json.Marshal(r)
		if err != nil || hostfile.WritePrivate(filepath.Join(state, grantFile), data) != nil {
			return tooltask.ErrDenied
		}
		return nil
	})
}

type workspace struct {
	receiptOnly            bool
	confirmPublication     func() error
	releasePublication     func()
	scope, revision, state string
	directories            []agenthost.Directory
	roots                  map[string]selectedRoot
}

func (a Access) snapshot() (workspace, error) {
	var w workspace
	scope, err := a.scope()
	if err != nil {
		return w, err
	}
	err = a.withRegistry(false, func(state string, r registry) error {
		w.state = state
		w.revision = sumJSON(r)
		w.scope = sumJSON([]string{scope, w.revision})
		w.roots = map[string]selectedRoot{}
		for id, root := range r.Roots {
			if !idPattern.MatchString(id) || !validOps(root.Allow) || !localPath(root.Path) || !publicPath(root.Path[3:]) || overlaps(root.Path, state) {
				return tooltask.ErrDenied
			}
			if scope != "local-owner" {
				selected := root.Sessions[scope]
				if len(selected) == 0 {
					continue
				}
				if !validOps(selected) {
					return tooltask.ErrDenied
				}
				root.Allow = slices.DeleteFunc(slices.Clone(root.Allow), func(op string) bool { return !slices.Contains(selected, op) })
				if len(root.Allow) == 0 {
					continue
				}
			}
			current, err := rootIdentity(root.Path)
			if err != nil || current != root.Identity {
				continue
			}
			w.roots[id] = root
			w.directories = append(w.directories, agenthost.Directory{ID: id, Path: ".", Source: "owner_selection", Operations: root.Allow})
		}
		slices.SortFunc(w.directories, func(a, b agenthost.Directory) int { return strings.Compare(a.ID, b.ID) })
		return nil
	})
	return w, err
}
