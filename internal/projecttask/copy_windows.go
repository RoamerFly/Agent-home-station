package projecttask

import (
	"io"
	"os"
	"path/filepath"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/tooltask"
)

// Source versions originate from server_read, including a zero-length read.
// Keep the same file pinned through the no-replace rename. A copy creates
// new bytes under the destination ACL and never alters the source.
func (a Access) copyFile(w workspace, req tooltask.Request, binary string, src, dst selectedRoot, p changeSpec, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication, out *tooltask.Outcome) error {
	// Discarding the original private payload requires its bound request
	// and both grants, but not the continued existence of the source.
	if p.Transfer != nil && p.Transfer.Abort {
		return a.upload(w, req, binary, dst, p, nil, nil, out, checkpoint, commit, j)
	}
	page, err := agenthost.PageDirectories(w.scope, w.directories, agenthost.DirectoryQuery{})
	if err != nil {
		return tooltask.ErrChanged
	}
	f, version, err := src.openFile(page.Version, p.Source)
	if err != nil {
		return err
	}
	defer f.Close()
	if version != p.ResourceVersion || p.Transfer != nil && p.Transfer.Total != f.Size {
		return tooltask.ErrChanged
	}
	if !singleDataStream(f.File) {
		return tooltask.ErrDenied
	}
	checkSource := func() error {
		if _, e := identity(f.File, filepath.Join(src.Path, filepath.FromSlash(p.Source))); e != nil {
			return e
		}
		current, e := src.fileVersion(page.Version, f)
		if e != nil || current != version || !singleDataStream(f.File) {
			return tooltask.ErrChanged
		}
		return nil
	}
	j.checkStage = func(parent, stage *os.File) error {
		if !singleDataStream(stage) {
			return tooltask.ErrDenied
		}
		return checkSource()
	}
	if p.Transfer != nil {
		slot, e := dst.projectTree(p.Path)
		if e != nil {
			return e
		}
		defer slot.parent.Close()
		if !p.Transfer.Probe && !slot.absent() {
			return errExists
		}
		parentID, e := renameToken(slot.parent)
		if e != nil {
			return e
		}
		j.copyParent = parentID
		checkFinal := j.checkStage
		j.checkStage = func(parent, stage *os.File) error {
			if id, err := renameToken(parent); err != nil || id != parentID {
				return tooltask.ErrChanged
			}
			return checkFinal(parent, stage)
		}
		part := io.NewSectionReader(f, p.Transfer.Offset, p.Bytes)
		return a.upload(w, req, binary, dst, p, part, nil, out, checkpoint, func(fn func() error) error {
			return commit(func() error {
				if slot.valid() != nil {
					return tooltask.ErrChanged
				}
				if e := checkSource(); e != nil {
					return e
				}
				return fn()
			})
		}, j)
	}
	progress := func(next tooltask.Progress) error {
		out.Progress = next
		if next.Processed > 0 && next.Processed < next.Total {
			j.event("copy_chunk")
		}
		return checkpoint(next)
	}
	// Expected describes the source. Never turn it into a condition for
	// replacing an existing destination.
	p.Digest, p.Expected, p.Bytes = p.Expected, "", f.Size
	result, err := dst.writeFile(p, f, progress, commit, j)
	if err == nil {
		out.Artifacts = []tooltask.Artifact{result}
	}
	return err
}
