package projecttask

import (
	"os"
	"path/filepath"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/tooltask"
)

// Source versions originate from server_read, including a zero-length read.
// Keep the same file pinned through the no-replace rename. A copy creates
// new bytes under the destination ACL and never alters the source.
func copyFile(w workspace, src, dst selectedRoot, p changeSpec, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication, out *tooltask.Outcome) (tooltask.Artifact, error) {
	var empty tooltask.Artifact
	page, err := agenthost.PageDirectories(w.scope, w.directories, agenthost.DirectoryQuery{})
	if err != nil {
		return empty, tooltask.ErrChanged
	}
	f, version, err := src.openFile(page.Version, p.Source)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	if version != p.ResourceVersion {
		return empty, tooltask.ErrChanged
	}
	if !singleDataStream(f.File) {
		return empty, tooltask.ErrDenied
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
	return dst.writeFile(p, f, progress, commit, j)
}
