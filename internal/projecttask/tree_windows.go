package projecttask

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

var (
	errNotEmpty    = errors.New("directory_not_empty")
	errTreeBlocked = errors.New("directory_blocked")
	errTreeVolume  = errors.New("same_volume_required")
)

type treeSpec struct {
	Recursive bool `json:"recursive"`
	Entries   int  `json:"entries"`
}

func (g selectedRoot) treeAllowed(right string, recursive bool) bool {
	// Original standalone grants may cover both kinds. Separate station
	// grants must not turn file access into a directory operation.
	return (right == "delete" || right == "restore") && (slices.Contains(g.Allow, right+"_directory") || slices.Contains(g.Allow, right)) &&
		slices.Contains(g.Allow, "read") && slices.Contains(g.Allow, "list") && (!recursive || slices.Contains(g.Allow, "recursive"))
}

// Both ends of a move are resolved against pinned directories. Never use
// the normal listing API here: a filtered or unreadable entry must block
// the entire operation, not disappear from the manifest.
type treeSlot struct {
	parent *os.File
	full   string
}

func (s treeSlot) valid() error {
	_, err := identity(s.parent, filepath.Dir(s.full))
	return err
}
func (s treeSlot) open(move bool) (*os.File, error) {
	if err := s.valid(); err != nil {
		return nil, err
	}
	access := uint32(windows.GENERIC_READ | windows.SYNCHRONIZE)
	if move {
		access |= windows.DELETE
	}
	f, err := openPinned(s.parent, filepath.Base(s.full), access, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	if _, err = identity(f, s.full); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (g selectedRoot) projectTree(name string) (treeSlot, error) {
	var slot treeSlot
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\*?<>\"|") || !publicPath(filepath.FromSlash(name)) {
		return slot, tooltask.ErrDenied
	}
	dir, e := g.openDir(path.Dir(name))
	if e != nil {
		return slot, e
	}
	defer dir.Close()
	slot.full = filepath.Join(g.Path, filepath.FromSlash(name))
	slot.parent, e = workspacefs.OpenDirectory(dir, ".")
	return slot, e
}

func (a Access) trashTree(w workspace, binary string, p changeSpec, create bool) (treeSlot, error) {
	var slot treeSlot
	state, e := a.statePath()
	if e != nil {
		return slot, e
	}
	folder := filepath.Join(state, "component-tasks", ID, "trash")
	open := workspacefs.OpenPath
	if create {
		open = workspacefs.EnsurePath
	}
	dir, e := open(folder)
	if e != nil {
		return slot, tooltask.ErrDenied
	}
	defer dir.Close()
	slot.full = filepath.Join(folder, trashName(w, binary, p))
	slot.parent, e = workspacefs.OpenDirectory(dir, ".")
	return slot, e
}

func sameTreeVolume(a, b *os.File) error {
	var x, y windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(a.Fd()), &x) != nil || windows.GetFileInformationByHandle(windows.Handle(b.Fd()), &y) != nil {
		return tooltask.ErrDenied
	}
	if x.VolumeSerialNumber != y.VolumeSerialNumber {
		return errTreeVolume
	}
	return nil
}

// Directories have no unnamed data stream. A named stream must never be
// silently moved as part of an apparently empty directory.
func plainDirectory(f *os.File) bool {
	var stream [64]byte
	err := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileStreamInfo, (*byte)(unsafe.Pointer(&stream[0])), uint32(len(stream)))
	return errors.Is(err, windows.ERROR_HANDLE_EOF)
}

type treeSnapshot struct {
	items  []tooltask.ManifestEntry
	bytes  int64
	rootID string
}

func (t treeSnapshot) artifact(scope, root, path, parent string, recursive bool) tooltask.Artifact {
	digest := sumJSON([]any{"tree-v1", scope, root, path, parent, recursive, t.items})
	return tooltask.Artifact{Ref: parent, Bytes: t.bytes, SHA256: digest}
}

// Root and descendants stay beneath their opened parent. The root's
// relative name is "." so the same manifest can verify a relocated tree.
func scanTree(f *os.File, full string, recursive bool, checkpoint func(int) error) (treeSnapshot, error) {
	return scanTarget(f, full, true, recursive, checkpoint)
}

func scanTarget(f *os.File, full string, directory, recursive bool, checkpoint func(int) error) (treeSnapshot, error) {
	return inspectTarget(f, full, directory, recursive, false, checkpoint)
}

func inspectTarget(f *os.File, full string, directory, recursive, copySource bool, checkpoint func(int) error) (treeSnapshot, error) {
	return inspectPinned(f, full, directory, recursive, copySource, checkpoint, nil)
}

// When pins is supplied, the caller holds every verified destination
// handle until source removal finishes. An open failure stops the move.
func inspectPinned(f *os.File, full string, directory, recursive, copySource bool, checkpoint func(int) error, pins *[]*os.File) (treeSnapshot, error) {
	var t treeSnapshot
	// Batch read-only progress updates, including repeated checks at the
	// same offset. Always check at the end, and again under the commit lock.
	last := -1
	var at time.Time
	check := func(count int) error {
		if last >= 1 && count-last < 32 && time.Since(at) < 50*time.Millisecond {
			return nil
		}
		last, at = count, time.Now()
		return checkpoint(count)
	}
	var visit func(*os.File, string, string, bool) error
	visit = func(handle *os.File, absolute, rel string, isDir bool) error {
		if err := check(len(t.items)); err != nil {
			return err
		}
		if _, e := identity(handle, absolute); e != nil {
			return errTreeBlocked
		}
		id, e := renameToken(handle)
		acl := fileSecurity(handle)
		if e != nil || acl == "" {
			return errTreeBlocked
		}
		if rel == "." {
			t.rootID = id
		}
		item := tooltask.ManifestEntry{Path: rel, Directory: isDir, Version: sumJSON([]string{id, acl})}
		if !isDir {
			st, err := handle.Stat()
			if err != nil || !st.Mode().IsRegular() || !treeFileAllowed(handle, copySource) || st.Size() > math.MaxInt64-t.bytes {
				return errTreeBlocked
			}
			item.Bytes = st.Size()
			item.SHA256, err = pinnedSHA256(handle, item.Bytes, func() error { return check(len(t.items)) })
			if err != nil {
				return err
			}
			t.bytes += item.Bytes
			t.items = append(t.items, item)
			return nil
		}
		if !plainDirectory(handle) {
			return errTreeBlocked
		}
		t.items = append(t.items, item)
		var children []os.DirEntry
		for {
			batch, err := handle.ReadDir(128)
			if err != nil && err != io.EOF {
				return errTreeBlocked
			}
			if !recursive && len(batch) > 0 {
				return errNotEmpty
			}
			children = append(children, batch...)
			if err == io.EOF {
				break
			}
			if e := check(len(t.items)); e != nil {
				return e
			}
		}
		slices.SortFunc(children, func(x, y os.DirEntry) int { return strings.Compare(x.Name(), y.Name()) })
		for _, child := range children {
			name := child.Name()
			if !publicPath(name) || strings.ContainsAny(name, "\\/*?<>\"|") || child.Type()&os.ModeSymlink != 0 {
				return errTreeBlocked
			}
			kind := uint32(windows.FILE_NON_DIRECTORY_FILE)
			if child.IsDir() {
				kind = windows.FILE_DIRECTORY_FILE
			}
			opened, err := openPinned(handle, name, windows.GENERIC_READ|windows.SYNCHRONIZE, windows.FILE_OPEN, kind)
			if err != nil {
				return errTreeBlocked
			}
			err = visit(opened, filepath.Join(absolute, name), path.Join(rel, name), child.IsDir())
			if pins != nil && err == nil {
				*pins = append(*pins, opened)
			} else {
				opened.Close()
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	err := visit(f, full, ".", directory)
	if err == nil {
		err = checkpoint(len(t.items))
	}
	return t, err
}

func (t treeSnapshot) page(requested *int, cursor, key string) (limit, offset, end int, err error) {
	limit = 200
	if requested != nil {
		limit = *requested
	}
	if limit < 1 {
		return 0, 0, 0, tooltask.ErrInvalid
	}
	if cursor != "" {
		digest, pos, ok := strings.Cut(cursor, ":")
		offset, err = strconv.Atoi(pos)
		if !ok || err != nil || digest != key || offset <= 0 || offset >= len(t.items) || strconv.Itoa(offset) != pos {
			return 0, 0, 0, tooltask.ErrChanged
		}
	}
	return limit, offset, offset + min(limit, len(t.items)-offset), nil
}

func treeFileAllowed(f *os.File, copySource bool) bool {
	if copySource {
		return singleDataStream(f)
	}
	return canReplace(f, f)
}

func (g selectedRoot) previewTree(w workspace, root string, raw json.RawMessage, check func() error) (any, any, error) {
	var q struct {
		Path      string `json:"path"`
		Permanent bool   `json:"permanent,omitempty"`
		File      bool   `json:"file,omitempty"`
		Recursive bool   `json:"recursive"`
		Limit     *int   `json:"limit,omitempty"`
		Cursor    string `json:"cursor,omitempty"`
	}
	if tooltask.Decode(raw, &q) != nil || q.Limit != nil && *q.Limit < 1 {
		return nil, nil, tooltask.ErrInvalid
	}
	if q.File && (!q.Permanent || q.Recursive || q.Cursor != "") {
		return nil, nil, tooltask.ErrInvalid
	}
	if q.Permanent {
		if !g.permanentAllowed(q.File, q.Recursive, false) {
			return nil, nil, tooltask.ErrDenied
		}
	} else if !g.treeAllowed("delete", q.Recursive) {
		return nil, nil, tooltask.ErrDenied
	}
	slot, err := g.projectTree(q.Path)
	if err != nil {
		return nil, nil, err
	}
	defer slot.parent.Close()
	if !q.Permanent {
		state, e := workspacefs.OpenPath(w.state)
		if e != nil {
			return nil, nil, tooltask.ErrDenied
		}
		defer state.Close()
		home, e := workspacefs.OpenDirectory(state, ".")
		if e != nil {
			return nil, nil, tooltask.ErrDenied
		}
		defer home.Close()
		if e = sameTreeVolume(slot.parent, home); e != nil {
			return nil, nil, e
		}
	}
	parent, err := renameToken(slot.parent)
	if err != nil {
		return nil, nil, err
	}
	f, err := slot.openTarget(q.File, false)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	t, err := scanTarget(f, slot.full, !q.File, q.Recursive, func(int) error { return check() })
	if err != nil {
		return nil, nil, err
	}
	artifact := t.artifact(w.scope, root, q.Path, parent, q.Recursive)
	cursorKey := artifact.SHA256
	if q.Permanent {
		cursorKey = t.confirmation(w.scope, root, q.Path, parent, q.Recursive)
	}
	limit, offset, end, err := t.page(q.Limit, q.Cursor, cursorKey)
	if err != nil {
		return nil, nil, err
	}
	result := map[string]any{"path": q.Path, "directory": treeSpec{q.Recursive, len(t.items)}, "expected_sha256": artifact.SHA256, "bytes": t.bytes, "offset": offset, "limit": limit, "manifest": t.items[offset:end]}
	if q.Permanent {
		result["permanent"] = true
		result["confirmation"] = cursorKey
		if q.File {
			delete(result, "directory")
			result["expected_sha256"] = t.items[0].SHA256
		}
	}
	if end < len(t.items) {
		q.Cursor = cursorKey + ":" + strconv.Itoa(end)
		return result, q, nil
	}
	return result, nil, nil
}
