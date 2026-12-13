package projecttask

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
)

type treeMove struct {
	project, trash    treeSlot
	parentID, vaultID string
	restore           bool
}

func (m treeMove) ends() (treeSlot, treeSlot) {
	if m.restore {
		return m.trash, m.project
	}
	return m.project, m.trash
}
func (m treeMove) close() {
	if m.project.parent != nil {
		m.project.parent.Close()
	}
	if m.trash.parent != nil {
		m.trash.parent.Close()
	}
}

func (a Access) treeLocations(w workspace, binary string, g selectedRoot, p changeSpec, restore, create bool) (treeMove, error) {
	m := treeMove{restore: restore}
	var e error
	m.project, e = g.projectTree(p.Path)
	if e == nil {
		m.trash, e = a.trashTree(w, binary, p, create)
	}
	if e == nil {
		e = sameTreeVolume(m.project.parent, m.trash.parent)
	}
	if e == nil {
		m.parentID, e = renameToken(m.project.parent)
	}
	if e == nil {
		m.vaultID, e = renameToken(m.trash.parent)
	}
	if e != nil {
		m.close()
		return treeMove{}, e
	}
	return m, nil
}

func (s treeSlot) absent() bool {
	if s.valid() != nil {
		return false
	}
	f, e := openPinned(s.parent, filepath.Base(s.full), windows.GENERIC_READ|windows.SYNCHRONIZE, windows.FILE_OPEN, 0)
	if e == nil {
		f.Close()
	}
	return errors.Is(e, errMissing)
}

func (m treeMove) scan(w workspace, req tooltask.Request, p changeSpec, slot treeSlot, check func(int) error) (treeSnapshot, tooltask.Artifact, error) {
	f, err := slot.open(false)
	if err != nil {
		return treeSnapshot{}, tooltask.Artifact{}, err
	}
	defer f.Close()
	t, err := scanTree(f, slot.full, p.Directory.Recursive, check)
	if err != nil {
		return treeSnapshot{}, tooltask.Artifact{}, err
	}
	artifact := t.artifact(w.scope, req.Resources[0], p.Path, m.parentID, p.Directory.Recursive)
	if len(t.items) != p.Directory.Entries || artifact.SHA256 != p.Expected {
		return treeSnapshot{}, tooltask.Artifact{}, tooltask.ErrChanged
	}
	return t, artifact, nil
}

// Only move the entire tree. There is no recursive unlink fallback on
// failure. Cross-volume transfers require a separate verified copy flow.
func (a Access) moveTree(w workspace, req tooltask.Request, binary string, g selectedRoot, p changeSpec, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication) error {
	restore := req.Operation == "server_restore"
	var expected tooltask.Artifact
	if restore {
		var err error
		expected, err = deletedArtifact(j, w, req, binary, p)
		if err != nil {
			return err
		}
	}
	m, err := a.treeLocations(w, binary, g, p, restore, !restore)
	if err != nil {
		return err
	}
	defer m.close()
	src, dst := m.ends()
	if !dst.absent() {
		return errExists
	}
	out.Progress = tooltask.Progress{Unit: "entries", Total: int64(p.Directory.Entries)}
	before, artifact, err := m.scan(w, req, p, src, func(n int) error {
		if n > p.Directory.Entries {
			return tooltask.ErrChanged
		}
		out.Progress.Processed = int64(n)
		return checkpoint(out.Progress)
	})
	if err != nil {
		return err
	}
	if restore && artifact != expected {
		return tooltask.ErrChanged
	}
	out.Progress.Processed = out.Progress.Total
	f, err := src.open(true)
	if err != nil {
		return err
	}
	defer f.Close()
	if id, e := renameToken(f); e != nil || id != before.rootID {
		return tooltask.ErrChanged
	}
	err = commit(func() error {
		if src.valid() != nil || dst.valid() != nil {
			return tooltask.ErrChanged
		}
		if _, e := identity(f, src.full); e != nil {
			return e
		}
		if !dst.absent() {
			return errExists
		}
		if e := j.prepare(m.project.parent, m.trash.parent, f, filepath.Base(m.trash.full), artifact); e != nil {
			return e
		}
		if e := renameExclusive(dst.parent, f, filepath.Base(dst.full)); e != nil {
			if errors.Is(e, windows.STATUS_NOT_SAME_DEVICE) {
				return errTreeVolume
			}
			return e
		}
		j.event("tree_moved")
		return nil
	})
	if err != nil {
		return err
	}
	// Children can be changed by another process between preflight and
	// rename. Re-enumerate through the same handle before accepting success.
	after, err := scanTree(f, dst.full, p.Directory.Recursive, func(int) error { return a.checkRevision(j.ctx, w.revision) })
	if err != nil || after.artifact(w.scope, req.Resources[0], p.Path, m.parentID, p.Directory.Recursive) != artifact {
		// If this job is still authorized, put the exact directory back. Never
		// displace a later occupant or try to reconstruct individual children.
		rollback := a.withRegistry(false, func(_ string, r registry) error {
			if sumJSON(r) != w.revision || !src.absent() || dst.valid() != nil {
				return errRecovery
			}
			if _, e := identity(f, dst.full); e != nil {
				return errRecovery
			}
			return renameExclusive(src.parent, f, filepath.Base(src.full))
		})
		if rollback != nil {
			return errRecovery
		}
		return tooltask.ErrChanged
	}
	if !src.absent() {
		return errRecovery
	}
	out.Manifest = after.items
	out.Artifacts = []tooltask.Artifact{artifact}
	return nil
}

func (a Access) verifyTree(ctx context.Context, w workspace, req tooltask.Request, binary string, g selectedRoot, p changeSpec, r tooltask.Receipt) error {
	m, e := a.treeLocations(w, binary, g, p, req.Operation == "server_restore", false)
	if e != nil {
		return e
	}
	defer m.close()
	src, dst := m.ends()
	t, artifact, e := m.scan(w, req, p, dst, func(int) error { return a.checkRevision(ctx, w.revision) })
	if e != nil || !src.absent() || len(r.Artifacts) != 1 || r.Artifacts[0] != artifact || sumJSON(t.items) != sumJSON(r.Manifest) {
		return tooltask.ErrChanged
	}
	return nil
}

// An interrupted rename is reconciled by position, identity and complete
// manifest. This path never executes (or reverses) a move.
func (a Access) recoverTree(ctx context.Context, w workspace, svc tooltask.Service, job pluginhost.Job, req tooltask.Request, g selectedRoot, p changeSpec, r publicationRecord) {
	m, err := a.treeLocations(w, svc.Digest, g, p, req.Operation == "server_restore", false)
	if err != nil {
		return
	}
	defer m.close()
	if m.parentID != r.Parent || m.vaultID != r.Original || filepath.Base(m.trash.full) != r.Temp {
		return
	}
	src, dst := m.ends()
	moved := src.absent()
	if moved {
		src, dst = dst, src
	}
	if !dst.absent() {
		return
	}
	f, err := src.open(false)
	if err != nil {
		return
	}
	// Hold the original root exclusively. Its children can still change
	// during the host round trip, so enumerate only after confirmation.
	defer f.Close()
	if id, e := renameToken(f); e != nil || id != r.Output {
		return
	}
	unlock, e := a.lockChanges()
	if e != nil {
		return
	}
	defer unlock()
	if w.confirmPublication != nil && w.confirmPublication() != nil {
		return
	}
	t, err := scanTree(f, src.full, p.Directory.Recursive, func(int) error { return a.checkRevision(ctx, w.revision) })
	if err != nil || t.rootID != r.Output || len(t.items) != p.Directory.Entries || r.Artifact.SHA256 != p.Expected ||
		t.artifact(w.scope, req.Resources[0], p.Path, m.parentID, p.Directory.Recursive) != r.Artifact {
		return
	}
	_ = a.withRegistry(false, func(_ string, current registry) error {
		if ctx.Err() != nil || sumJSON(current) != w.revision || !dst.absent() || src.valid() != nil {
			return errRecovery
		}
		n := int64(len(t.items))
		out := tooltask.Outcome{Progress: tooltask.Progress{Unit: "entries", Processed: n, Total: n}}
		if moved {
			out.Manifest = t.items
			out.Artifacts = []tooltask.Artifact{r.Artifact}
			raw, _ := json.Marshal(out)
			_, e := svc.Store.CompleteJob(ctx, job.ID, job.Revision, nil, raw)
			return e
		}
		out.ErrorCode = "not_deleted"
		if m.restore {
			out.ErrorCode = "not_published"
		}
		raw, _ := json.Marshal(out)
		_, e := svc.Store.FailJob(ctx, job.ID, job.Revision, raw)
		return e
	})
}

func (a Access) inspectTree(ctx context.Context, w workspace, req tooltask.Request, binary string, p changeSpec, out tooltask.Outcome) (TrashInfo, error) {
	var empty TrashInfo
	slot, e := a.trashTree(w, binary, p, false)
	if e != nil {
		return empty, e
	}
	defer slot.parent.Close()
	f, e := slot.open(false)
	if e != nil {
		return empty, e
	}
	defer f.Close()
	t, e := scanTree(f, slot.full, p.Directory.Recursive, func(int) error { return ctx.Err() })
	artifact := out.Artifacts[0]
	if e != nil || t.artifact(w.scope, req.Resources[0], p.Path, artifact.Ref, p.Directory.Recursive) != artifact || sumJSON(t.items) != sumJSON(out.Manifest) {
		return empty, tooltask.ErrChanged
	}
	return TrashInfo{Root: req.Resources[0], Path: p.Path, Directory: true, Copy: filepath.Join("component-tasks", ID, "trash", filepath.Base(slot.full)), Bytes: t.bytes, SHA256: p.Expected}, nil
}
