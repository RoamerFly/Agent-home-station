package projecttask

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

const stagingPrefix = ".ahs-pending-"

var errExists = errors.New("already_exists")
var errRecovery = errors.New("recovery_required")

// Never resolve the final name through an ambient path. The directory is
// already pinned. Both old and new files stay locked through publication.
func relativeFile(parent *os.File, name string, create bool) (*os.File, error) {
	return openRelativeFile(parent, name, create, create)
}

func openRelativeFile(parent *os.File, name string, create, writable bool) (*os.File, error) {
	access, disposition := uint32(windows.GENERIC_READ|windows.DELETE|windows.SYNCHRONIZE), uint32(windows.FILE_OPEN)
	if writable {
		access |= windows.GENERIC_WRITE
	}
	if create {
		disposition = windows.FILE_CREATE
	}
	return openPinned(parent, name, access, disposition, windows.FILE_NON_DIRECTORY_FILE)
}

func openPinned(parent *os.File, name string, access, disposition, kind uint32) (*os.File, error) {
	value, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, tooltask.ErrInvalid
	}
	attrs := windows.OBJECT_ATTRIBUTES{Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})), RootDirectory: windows.Handle(parent.Fd()), ObjectName: value, Attributes: windows.OBJ_CASE_INSENSITIVE}
	var h windows.Handle
	err = windows.NtCreateFile(&h, access, &attrs, &windows.IO_STATUS_BLOCK{}, nil, windows.FILE_ATTRIBUTE_NORMAL, 0, disposition, windows.FILE_SYNCHRONOUS_IO_NONALERT|kind|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	if err != nil {
		if errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) {
			return nil, errMissing
		}
		return nil, tooltask.ErrDenied
	}
	return os.NewFile(uintptr(h), name), nil
}

// A successful rename never displaces a file, including a concurrent create.
func renameExclusive(parent, f *os.File, name string) error {
	var info struct {
		Replace byte
		Root    windows.Handle
		Length  uint32
		Name    [256]uint16
	}
	units, err := windows.UTF16FromString(name)
	if err != nil || len(units) > len(info.Name) {
		return tooltask.ErrInvalid
	}
	info.Root = windows.Handle(parent.Fd())
	info.Length = uint32(len(units)-1) * 2
	copy(info.Name[:], units)
	err = windows.NtSetInformationFile(windows.Handle(f.Fd()), &windows.IO_STATUS_BLOCK{}, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Offsetof(info.Name))+info.Length, windows.FileRenameInformation)
	if errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) {
		return errExists
	}
	return err
}

func discardPinned(f *os.File) error {
	return setDiscard(f, 1)
}
func setDiscard(f *os.File, flag byte) error {
	return windows.NtSetInformationFile(windows.Handle(f.Fd()), &windows.IO_STATUS_BLOCK{}, &flag, 1, windows.FileDispositionInformation)
}

func (g selectedRoot) mkdir(p changeSpec, commit func(func() error) error) error {
	return commit(func() error {
		parts := strings.Split(p.Path, "/")
		parent := "."
		for i, name := range parts {
			dir, err := g.openDir(parent)
			if err != nil {
				return err
			}
			if _, err = dir.Lstat(name); errors.Is(err, os.ErrNotExist) {
				if !p.Parents && i < len(parts)-1 {
					dir.Close()
					return errMissing
				}
				err = dir.Mkdir(name, 0700)
			} else if err == nil && i == len(parts)-1 {
				err = errExists
			}
			dir.Close()
			if err != nil {
				return err
			}
			parent = path.Join(parent, name)
		}
		dir, err := g.openDir(p.Path)
		if err == nil {
			dir.Close()
		}
		return err
	})
}

// Replacement changes file identity. Refuse to silently lose alternate
// streams, protected attributes or a different owner / access policy.
func canReplace(old, stage *os.File) bool {
	h := windows.Handle(old.Fd())
	var meta windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &meta) != nil || meta.FileAttributes & ^uint32(windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_ATTRIBUTE_ARCHIVE) != 0 {
		return false
	}
	if !singleDataStream(old) {
		return false
	}
	acl := fileSecurity(old)
	return acl != "" && acl == fileSecurity(stage)
}
func singleDataStream(f *os.File) bool {
	h := windows.Handle(f.Fd())
	var stream struct {
		Next, Length    uint32
		Size, Allocated int64
		Name            [16]uint16
	}
	if windows.GetFileInformationByHandleEx(h, windows.FileStreamInfo, (*byte)(unsafe.Pointer(&stream)), uint32(unsafe.Sizeof(stream))) != nil || stream.Next != 0 || stream.Length != 14 || windows.UTF16ToString(stream.Name[:7]) != "::$DATA" {
		return false
	}
	return true
}

func fileSecurity(f *os.File) string {
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return ""
	}
	return sd.String()
}

// Stream the unchanged portions of an edit into the new file. The expected
// digest always covers the entire original, including the removed interval.
func stageChange(old, stage *os.File, p changeSpec, data io.Reader, progress func(tooltask.Progress) error) (tooltask.Artifact, error) {
	var result tooltask.Artifact
	var size int64
	if old != nil {
		st, err := old.Stat()
		if err != nil || !st.Mode().IsRegular() || !canReplace(old, stage) {
			return result, tooltask.ErrDenied
		}
		size = st.Size()
	}
	if p.Offset > size || p.Length != nil && *p.Length > size-p.Offset {
		return result, tooltask.ErrInvalid
	}
	end := size
	if p.Length != nil {
		end = p.Offset + *p.Length
	}
	before, after := sha256.New(), sha256.New()
	dst := io.MultiWriter(stage, after)
	if p.Bytes > math.MaxInt64-size {
		return result, tooltask.ErrInvalid
	}
	progressState := tooltask.Progress{Unit: "bytes", Total: size + p.Bytes}
	buf := make([]byte, 1<<20)
	transfer := func(r io.Reader, w io.Writer, n int64) error {
		for n > 0 {
			if err := progress(progressState); err != nil {
				return err
			}
			chunk := buf[:min(n, int64(len(buf)))]
			if _, err := io.ReadFull(r, chunk); err != nil {
				return err
			}
			if _, err := w.Write(chunk); err != nil {
				return err
			}
			n -= int64(len(chunk))
			progressState.Processed += int64(len(chunk))
		}
		return nil
	}
	if old != nil {
		if err := transfer(old, io.MultiWriter(before, dst), p.Offset); err != nil {
			return result, err
		}
		if err := transfer(old, before, end-p.Offset); err != nil {
			return result, err
		}
	}
	inputHash := sha256.New()
	if err := transfer(data, io.MultiWriter(dst, inputHash), p.Bytes); err != nil {
		return result, err
	}
	if hex.EncodeToString(inputHash.Sum(nil)) != p.Digest {
		return result, tooltask.ErrChanged
	}
	if old != nil {
		if err := transfer(old, io.MultiWriter(before, dst), size-end); err != nil {
			return result, err
		}
		if hex.EncodeToString(before.Sum(nil)) != p.Expected {
			return result, tooltask.ErrChanged
		}
	}
	if err := stage.Sync(); err != nil {
		return result, err
	}
	result = tooltask.Artifact{Ref: "output", Bytes: size - (end - p.Offset) + p.Bytes, SHA256: hex.EncodeToString(after.Sum(nil))}
	return result, progress(progressState)
}

func (g selectedRoot) writeFile(p changeSpec, data io.Reader, progress func(tooltask.Progress) error, commit func(func() error) error, journal *publication) (tooltask.Artifact, error) {
	var empty tooltask.Artifact
	dir, err := g.openDir(path.Dir(p.Path))
	if err != nil {
		return empty, err
	}
	defer dir.Close()
	parent, err := workspacefs.OpenDirectory(dir, ".")
	if err != nil {
		return empty, err
	}
	defer parent.Close()
	name := path.Base(p.Path)
	full := filepath.Join(g.Path, filepath.FromSlash(p.Path))
	var old *os.File
	if p.Expected != "" {
		old, err = relativeFile(parent, name, false)
		if err != nil {
			return empty, err
		}
		defer old.Close()
		if _, err = identity(old, full); err != nil {
			return empty, err
		}
	} else if _, err = dir.Lstat(name); err == nil {
		return empty, errExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return empty, tooltask.ErrDenied
	}
	temp := stagingPrefix + rand.Text()
	stage, err := relativeFile(parent, temp, true)
	if err != nil {
		return empty, err
	}
	defer stage.Close()
	published := false
	defer func() {
		if !published && !errors.Is(err, errRecovery) {
			_ = discardPinned(stage)
		}
	}()
	// If the process stops mid-copy, Windows drops the incomplete stage.
	// Only a durable publication record permits keeping it across exit.
	if p.Source != "" {
		if _, err = identity(stage, filepath.Join(filepath.Dir(full), temp)); err != nil {
			return empty, err
		}
		if err = discardPinned(stage); err != nil {
			return empty, err
		}
		// Windows may refuse long-name queries while deletion is pending.
		// Recheck the path on this exclusive handle before publication.
		sealTransfer := journal.seal
		journal.seal = func() error {
			if e := setDiscard(stage, 0); e != nil {
				return e
			}
			if _, e := identity(stage, filepath.Join(filepath.Dir(full), temp)); e != nil {
				return e
			}
			if sealTransfer != nil {
				return sealTransfer()
			}
			return nil
		}
	}
	result, err := stageChange(old, stage, p, data, progress)
	if err != nil {
		return empty, err
	}
	if p.Source != "" {
		digest, e := pinnedSHA256(stage, result.Bytes, func() error {
			return progress(tooltask.Progress{Unit: "bytes", Processed: result.Bytes, Total: result.Bytes})
		})
		if e != nil {
			return empty, e
		}
		if digest != result.SHA256 {
			return empty, tooltask.ErrChanged
		}
	}
	err = commit(func() error {
		if _, err := identity(parent, filepath.Dir(full)); err != nil {
			return err
		}
		if p.Source == "" {
			if _, err := identity(stage, filepath.Join(filepath.Dir(full), temp)); err != nil {
				return err
			}
		}
		if old != nil {
			if _, err := identity(old, full); err != nil {
				return err
			}
		}
		if err := journal.prepare(parent, old, stage, temp, result); err != nil {
			return err
		}
		if old != nil {
			// Keep the exact verified original until the new name is secured.
			// A competing writer wins an empty slot but is never overwritten.
			if err := renameExclusive(parent, old, temp+"-original"); err != nil {
				return err
			}
			journal.event("original_moved")
		}
		if err := renameExclusive(parent, stage, name); err != nil {
			if old != nil && renameExclusive(parent, old, name) != nil {
				return errRecovery
			}
			return err
		}
		published = true
		journal.event("output_published")
		if old != nil && discardPinned(old) != nil {
			return errRecovery
		}
		journal.event("backup_disposed")
		return nil
	})
	return result, err
}
