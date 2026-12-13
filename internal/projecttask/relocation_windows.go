package projecttask

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
)

func isRelocation(op string) bool {
	return op == "server_rename" || op == "server_move"
}

// Keep both parent handles live. Their file IDs survive a rename, but
// the expected full names must still resolve under the original grants.
type relocation struct {
	cross                      bool
	from, to                   treeSlot
	sourceParent, targetParent string
}

func (m relocation) close() {
	if m.from.parent != nil {
		m.from.parent.Close()
	}
	if m.to.parent != nil {
		m.to.parent.Close()
	}
}
func relocationPaths(source, target selectedRoot, p changeSpec, rename bool) (relocation, error) {
	var m relocation
	var err error
	m.from, err = source.projectTree(p.Source)
	if err == nil {
		m.to, err = target.projectTree(p.Path)
	}
	if err == nil {
		err = sameTreeVolume(m.from.parent, m.to.parent)
		if errors.Is(err, errTreeVolume) && !rename {
			m.cross = true
			err = nil
		}
	}
	if err == nil {
		m.sourceParent, err = renameToken(m.from.parent)
	}
	if err == nil {
		m.targetParent, err = renameToken(m.to.parent)
	}
	if err == nil && (m.sourceParent == m.targetParent) != rename {
		err = tooltask.ErrInvalid
	}
	if err != nil {
		m.close()
		return relocation{}, err
	}
	return m, nil
}

func relocationArtifact(t treeSnapshot, p changeSpec) (tooltask.Artifact, error) {
	if len(t.items) != p.itemCount() || t.items[0].Directory != (p.Directory != nil) {
		return tooltask.Artifact{}, tooltask.ErrChanged
	}
	result := tooltask.Artifact{Ref: "output", SHA256: t.items[0].SHA256, Bytes: t.bytes}
	if p.Directory != nil {
		result = t.copyArtifact()
	}
	if result.SHA256 != p.Expected {
		return tooltask.Artifact{}, tooltask.ErrChanged
	}
	return result, nil
}

// server_read pins a read-only handle. Reopening for DELETE access must
// select the same file and change time before accepting the content hash.
func (m relocation) openSource(w workspace, req tooltask.Request, g selectedRoot, p changeSpec, check func(int) error) (*os.File, treeSnapshot, error) {
	var t treeSnapshot
	if p.Directory != nil {
		var err error
		t, err = m.from.snapshot(p.recursive(), false, check)
		if err != nil {
			return nil, t, err
		}
		if t.artifact(w.scope, req.Resources[0], p.Source, m.sourceParent, p.recursive()).SHA256 != p.ResourceVersion {
			return nil, t, tooltask.ErrChanged
		}
		f, e := m.from.open(true)
		if e != nil {
			return nil, t, e
		}
		if e = matchTreeVersion(f, m.from.full, t.items[0], false); e != nil {
			f.Close()
			return nil, t, e
		}
		return f, t, nil
	}
	page, err := agenthost.PageDirectories(w.scope, w.directories, agenthost.DirectoryQuery{})
	if err != nil {
		return nil, t, err
	}
	input, version, err := g.openFile(page.Version, p.Source)
	if err != nil {
		return nil, t, err
	}
	id, idErr := renameToken(input.File)
	stamp, timeErr := fileChangeTime(input.File)
	input.Close()
	if idErr != nil || timeErr != nil || version != p.ResourceVersion {
		return nil, t, tooltask.ErrChanged
	}
	f, err := m.from.openTarget(true, true)
	if err != nil {
		return nil, t, err
	}
	current, e := fileChangeTime(f)
	token, tokenErr := renameToken(f)
	if e != nil || current != stamp || tokenErr != nil || token != id {
		f.Close()
		return nil, t, tooltask.ErrChanged
	}
	t, err = scanTarget(f, m.from.full, false, false, check)
	if err != nil {
		f.Close()
		return nil, t, err
	}
	return f, t, nil
}

func (a Access) relocate(w workspace, req tooltask.Request, binary string, source, target selectedRoot, p changeSpec, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication) error {
	out.Progress = tooltask.Progress{Unit: "entries", Total: int64(p.itemCount())}
	m, err := relocationPaths(source, target, p, req.Operation == "server_rename")
	if err != nil {
		return err
	}
	defer m.close()
	if p.ResumeFrom != "" {
		if !m.cross {
			return tooltask.ErrInvalid
		}
		return a.resumeVolumeMove(w, req, binary, m, p, out, checkpoint, commit, j)
	}
	if !m.to.absent() {
		return errExists
	}
	f, before, err := m.openSource(w, req, source, p, func(n int) error {
		if n > p.itemCount() {
			return tooltask.ErrChanged
		}
		return checkpoint(out.Progress)
	})
	if err != nil {
		return err
	}
	defer f.Close()
	artifact, err := relocationArtifact(before, p)
	if err != nil {
		return err
	}
	if m.cross {
		return a.moveAcrossVolumes(w, m, p, f, before, artifact, out, checkpoint, commit, j)
	}
	j.copyVersion = copyPrefix(before.items)
	j.event("relocation_checked")
	err = commit(func() error {
		if m.from.valid() != nil || m.to.valid() != nil {
			return tooltask.ErrChanged
		}
		if e := matchTreeVersion(f, m.from.full, before.items[0], false); e != nil {
			return e
		}
		if !m.to.absent() {
			return errExists
		}
		if e := j.prepare(m.from.parent, m.to.parent, f, "", artifact); e != nil {
			return e
		}
		if e := renameExclusive(m.to.parent, f, filepath.Base(m.to.full)); e != nil {
			if errors.Is(e, windows.STATUS_NOT_SAME_DEVICE) {
				return errTreeVolume
			}
			return e
		}
		j.event("relocated")
		return nil
	})
	if err != nil {
		return err
	}
	// Changes to children do not require a handle to their root. Check
	// the entire result before reporting it, including every file ID.
	after, err := scanTarget(f, m.to.full, p.Directory != nil, p.recursive(), func(int) error { return a.checkRevision(j.ctx, w.revision) })
	if err != nil || !slices.Equal(before.items, after.items) {
		// Only restore this exact object to a still empty original name.
		rollback := a.withRegistry(false, func(_ string, now registry) error {
			if sumJSON(now) != w.revision || !m.from.absent() || m.to.valid() != nil {
				return errRecovery
			}
			if _, e := identity(f, m.to.full); e != nil {
				return errRecovery
			}
			return renameExclusive(m.from.parent, f, filepath.Base(m.from.full))
		})
		if rollback != nil {
			return errRecovery
		}
		return tooltask.ErrChanged
	}
	if !m.from.absent() || m.to.valid() != nil {
		return errRecovery
	}
	out.Progress.Processed = out.Progress.Total
	out.Artifacts = []tooltask.Artifact{artifact}
	out.Manifest = after.items
	return nil
}

func (a Access) verifyRelocation(ctx context.Context, w workspace, req tooltask.Request, p changeSpec, r tooltask.Receipt) error {
	m, err := relocationPaths(w.roots[req.Resources[0]], w.roots[req.Resources[len(req.Resources)-1]], p, req.Operation == "server_rename")
	if err != nil {
		return err
	}
	defer m.close()
	if m.cross && (r.Move == nil || !r.Move.TargetVerified || r.Move.SourceState != "removed" || r.Move.Remaining != 0 || r.Progress.Processed != int64(p.itemCount())) {
		return tooltask.ErrChanged
	}
	f, e := m.to.openTarget(p.Directory == nil, false)
	if e != nil {
		return e
	}
	defer f.Close()
	t, e := scanTarget(f, m.to.full, p.Directory != nil, p.recursive(), func(int) error { return a.checkRevision(ctx, w.revision) })
	if e != nil {
		return e
	}
	artifact, e := relocationArtifact(t, p)
	if e != nil || !m.from.absent() || len(r.Artifacts) != 1 || r.Artifacts[0] != artifact || !slices.Equal(t.items, r.Manifest) {
		return tooltask.ErrChanged
	}
	return nil
}

// Reconcile only when exactly one name holds the original object and
// the two recorded parents still match. Never retry or reverse the move.
func (a Access) recoverRelocation(ctx context.Context, w workspace, svc tooltask.Service, job pluginhost.Job, req tooltask.Request, p changeSpec, r publicationRecord) {
	m, err := relocationPaths(w.roots[req.Resources[0]], w.roots[req.Resources[len(req.Resources)-1]], p, req.Operation == "server_rename")
	if err != nil {
		return
	}
	defer m.close()
	if r.Parent != m.sourceParent || r.Original != m.targetParent || r.Temp != "" || r.Artifact.SHA256 != p.Expected {
		return
	}
	current, other := m.from, m.to
	moved := m.from.absent()
	if moved {
		current, other = other, current
	}
	if !other.absent() {
		return
	}
	f, err := current.openTarget(p.Directory == nil, false)
	if err != nil {
		return
	}
	defer f.Close()
	t, err := scanTarget(f, current.full, p.Directory != nil, p.recursive(), func(int) error { return a.checkRevision(ctx, w.revision) })
	if err != nil || t.rootID != r.Output || copyPrefix(t.items) != r.CopyVersion {
		return
	}
	artifact, err := relocationArtifact(t, p)
	if err != nil || artifact != r.Artifact {
		return
	}
	unlock, e := a.lockChanges()
	if e != nil {
		return
	}
	defer unlock()
	_ = a.withRegistry(false, func(_ string, now registry) error {
		if ctx.Err() != nil || sumJSON(now) != w.revision || current.valid() != nil || !other.absent() {
			return errRecovery
		}
		out := tooltask.Outcome{Progress: tooltask.Progress{Unit: "entries", Total: int64(p.itemCount())}}
		if moved {
			out.Progress.Processed = out.Progress.Total
			out.Manifest = t.items
			out.Artifacts = []tooltask.Artifact{artifact}
			raw, _ := json.Marshal(out)
			_, e := svc.Store.CompleteJob(ctx, job.ID, job.Revision, nil, raw)
			return e
		}
		out.ErrorCode = "not_moved"
		raw, _ := json.Marshal(out)
		_, e := svc.Store.FailJob(ctx, job.ID, job.Revision, raw)
		return e
	})
}
