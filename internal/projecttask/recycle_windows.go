package projecttask

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"

	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

// The vault lives outside every project, including when state and project
// are on different volumes. Never interpret the supplied ID as a filename.
func trashName(w workspace, binary string, p changeSpec) string {
	return sumJSON([]string{"trash-v1", w.scope, binary, p.RestoreID})
}

func (a Access) openTrash(w workspace, binary string, p changeSpec, create bool) (*os.File, error) {
	state, err := a.statePath()
	if err != nil {
		return nil, err
	}
	folder := filepath.Join(state, "component-tasks", ID, "trash")
	open := workspacefs.OpenPath
	if create {
		open = workspacefs.EnsurePath
	}
	dir, err := open(folder)
	if err != nil {
		return nil, tooltask.ErrDenied
	}
	defer dir.Close()
	parent, err := workspacefs.OpenDirectory(dir, ".")
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if _, err = identity(parent, folder); err != nil {
		return nil, err
	}
	name := trashName(w, binary, p)
	f, err := relativeFile(parent, name, create)
	if err != nil {
		return nil, err
	}
	if _, err = identity(f, filepath.Join(folder, name)); err != nil || !canReplace(f, f) {
		f.Close()
		return nil, tooltask.ErrDenied
	}
	return f, nil
}

// An identical byte sequence in a replaced parent, a different backup
// or a destination with a different inherited ACL is not a valid restore.
func trashProof(parent, backup, projectFile *os.File) (string, error) {
	dir, err := renameToken(parent)
	if err != nil {
		return "", err
	}
	token, err := renameToken(backup)
	acl := fileSecurity(projectFile)
	if err != nil || acl == "" {
		return "", tooltask.ErrDenied
	}
	return sumJSON([]string{dir, token, acl}), nil
}

func checkTrashFile(f *os.File, artifact tooltask.Artifact, check func() error) error {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != artifact.Bytes {
		return tooltask.ErrChanged
	}
	hash, err := pinnedSHA256(f, st.Size(), check)
	if err != nil {
		return err
	}
	if hash != artifact.SHA256 {
		return tooltask.ErrChanged
	}
	return nil
}

func (a Access) verifyDeleted(ctx context.Context, w workspace, binary string, g selectedRoot, p changeSpec, r tooltask.Receipt) error {
	if len(r.Artifacts) != 1 || r.Artifacts[0].SHA256 != p.Expected {
		return tooltask.ErrChanged
	}
	dir, err := g.openDir(path.Dir(p.Path))
	if err != nil {
		return err
	}
	defer dir.Close()
	backup, err := a.openTrash(w, binary, p, false)
	if err != nil {
		return err
	}
	defer backup.Close()
	if err = checkTrashFile(backup, r.Artifacts[0], func() error { return a.checkRevision(ctx, w.revision) }); err != nil {
		return err
	}
	if _, err = dir.Lstat(path.Base(p.Path)); !errors.Is(err, os.ErrNotExist) {
		return tooltask.ErrChanged
	}
	return nil
}

func deletedArtifact(j *publication, w workspace, req tooltask.Request, binary string, p changeSpec) (tooltask.Artifact, error) {
	var empty tooltask.Artifact
	job, err := j.store.ComponentJob(j.ctx, ID, req.Caller, p.RestoreID)
	var original tooltask.Request
	var intent changeSpec
	var out tooltask.Outcome
	if err != nil || job.State != "completed" || job.Tool != "server_delete" || job.Context.Authorization != w.scope || job.PackageDigest != binary ||
		tooltask.Decode(job.Arguments, &original) != nil || original.Operation != job.Tool || original.TaskID != p.RestoreID || original.Caller != req.Caller ||
		!slices.Equal(original.Resources, req.Resources) || tooltask.Decode(original.Parameters, &intent) != nil || sumJSON(intent) != sumJSON(p) ||
		tooltask.Decode(job.Result, &out) != nil || len(out.Artifacts) != 1 || out.Artifacts[0].SHA256 != p.Expected {
		return empty, tooltask.ErrDenied
	}
	return out.Artifacts[0], nil
}

func (a Access) recycle(w workspace, req tooltask.Request, binary string, g selectedRoot, p changeSpec, progress func(tooltask.Progress) error, commit func(func() error) error, j *publication) (tooltask.Artifact, error) {
	var empty tooltask.Artifact
	if req.Operation == "server_restore" {
		original, err := deletedArtifact(j, w, req, binary, p)
		if err != nil {
			return empty, err
		}
		backup, err := a.openTrash(w, binary, p, false)
		if err != nil {
			return empty, err
		}
		defer backup.Close()
		st, err := backup.Stat()
		if err != nil || st.Size() != original.Bytes {
			return empty, tooltask.ErrChanged
		}
		j.trashID, err = renameToken(backup)
		if err != nil {
			return empty, err
		}
		j.checkStage = func(parent, stage *os.File) error {
			proof, e := trashProof(parent, backup, stage)
			if e != nil || proof != original.Ref {
				return tooltask.ErrChanged
			}
			return nil
		}
		// Restore is a no-replace create. The input digest is checked while
		// streaming the private copy; it cannot be supplied by the caller.
		create := changeSpec{Path: p.Path, Bytes: original.Bytes, Digest: original.SHA256}
		return g.writeFile(create, backup, progress, func(publish func() error) error {
			return commit(func() error {
				if err := publish(); err != nil {
					return err
				}
				if discardPinned(backup) != nil {
					return errRecovery
				}
				j.event("trash_consumed")
				return nil
			})
		}, j)
	}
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
	source, err := relativeFile(parent, path.Base(p.Path), false)
	if err != nil {
		return empty, err
	}
	defer source.Close()
	full := filepath.Join(g.Path, filepath.FromSlash(p.Path))
	if _, err = identity(source, full); err != nil {
		return empty, err
	}
	st, err := source.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return empty, tooltask.ErrDenied
	}
	// Refuse to delete a file we could not faithfully recreate under
	// current inherited access rules. Dispose of the empty probe immediately.
	probe, err := relativeFile(parent, stagingPrefix+rand.Text(), true)
	if err != nil {
		return empty, err
	}
	allowed := canReplace(source, probe)
	err = discardPinned(probe)
	probe.Close()
	if !allowed || err != nil {
		return empty, tooltask.ErrDenied
	}
	backup, err := a.openTrash(w, binary, p, true)
	if err != nil {
		return empty, err
	}
	defer backup.Close()
	keep := false
	defer func() {
		if !keep {
			_ = discardPinned(backup)
		}
	}()
	size := st.Size()
	// Count both the source copy and independent readback.
	total := size * 2
	artifact, err := stageChange(nil, backup, changeSpec{Bytes: size, Digest: p.Expected}, source, func(x tooltask.Progress) error {
		x.Total = total
		return progress(x)
	})
	if err != nil {
		return empty, err
	}
	hash, err := hashWithProgress(backup, size, func(verified int64) error {
		return progress(tooltask.Progress{Unit: "bytes", Total: total, Processed: size + verified})
	})
	if err != nil {
		return empty, err
	}
	if hash != artifact.SHA256 {
		return empty, tooltask.ErrChanged
	}
	artifact.Ref, err = trashProof(parent, backup, source)
	if err != nil {
		return empty, err
	}
	err = commit(func() error {
		if _, e := identity(parent, filepath.Dir(full)); e != nil {
			return e
		}
		if _, e := identity(source, full); e != nil {
			return e
		}
		name := trashName(w, binary, p)
		state, e := a.statePath()
		if e != nil {
			return e
		}
		if _, e = identity(backup, filepath.Join(state, "component-tasks", ID, "trash", name)); e != nil {
			return e
		}
		if proof, e := trashProof(parent, backup, source); e != nil || proof != artifact.Ref {
			return tooltask.ErrChanged
		}
		if e := j.prepare(parent, source, backup, name, artifact); e != nil {
			return e
		}
		if e := discardPinned(source); e != nil {
			return e
		}
		keep = true
		if source.Close() != nil {
			return errRecovery
		}
		j.event("source_removed")
		if _, e := dir.Lstat(path.Base(p.Path)); !errors.Is(e, os.ErrNotExist) {
			return errRecovery
		}
		return nil
	})
	return artifact, err
}

// Recover never issues a second delete. Only an absent source with a
// verified copy, or the unchanged original still in place, is conclusive.
func (a Access) recoverDeletion(ctx context.Context, w workspace, svc tooltask.Service, job pluginhost.Job, g selectedRoot, p changeSpec, r publicationRecord) {
	if r.Temp != trashName(w, svc.Digest, p) || r.Artifact.SHA256 != p.Expected {
		return
	}
	backup, err := a.openTrash(w, svc.Digest, p, false)
	if err != nil {
		return
	}
	defer backup.Close()
	check := func() error { return a.checkRevision(ctx, w.revision) }
	if token, e := renameToken(backup); e != nil || token != r.Output || checkTrashFile(backup, r.Artifact, check) != nil {
		return
	}
	dir, err := g.openDir(path.Dir(p.Path))
	if err != nil {
		return
	}
	defer dir.Close()
	parent, err := workspacefs.OpenDirectory(dir, ".")
	if err != nil {
		return
	}
	defer parent.Close()
	if token, e := renameToken(parent); e != nil || token != r.Parent {
		return
	}
	name := path.Base(p.Path)
	source, err := relativeFile(parent, name, false)
	if err != nil && !errors.Is(err, errMissing) {
		return
	}
	full := filepath.Join(g.Path, filepath.FromSlash(p.Path))
	if source != nil {
		defer source.Close()
		if _, e := identity(source, full); e != nil || !canReplace(source, source) {
			return
		}
		if token, e := renameToken(source); e != nil || token != r.Original || checkTrashFile(source, r.Artifact, check) != nil {
			return
		}
	}
	unlock, err := a.lockChanges()
	if err != nil {
		return
	}
	defer unlock()
	if w.confirmPublication != nil && w.confirmPublication() != nil {
		return
	}
	_ = a.withRegistry(false, func(_ string, current registry) error {
		if ctx.Err() != nil || sumJSON(current) != w.revision {
			return tooltask.ErrChanged
		}
		if _, e := identity(parent, filepath.Dir(full)); e != nil {
			return e
		}
		total := r.Artifact.Bytes * 2
		out := tooltask.Outcome{Progress: tooltask.Progress{Unit: "bytes", Total: total, Processed: total}}
		if source == nil {
			if _, e := dir.Lstat(name); !errors.Is(e, os.ErrNotExist) {
				return errRecovery
			}
			out.Artifacts = []tooltask.Artifact{r.Artifact}
			raw, _ := json.Marshal(out)
			_, e := svc.Store.CompleteJob(ctx, job.ID, job.Revision, nil, raw)
			return e
		}
		out.ErrorCode = "not_deleted"
		raw, _ := json.Marshal(out)
		if _, e := svc.Store.FailJob(ctx, job.ID, job.Revision, raw); e != nil {
			return e
		}
		return discardPinned(backup)
	})
}

// TrashInfo is only for the local owner CLI and station owner history. Never forward vault locations
// into application replies or automatically reauthorize an expired session.
type TrashInfo struct {
	Directory bool   `json:"directory,omitempty"`
	Root      string `json:"root_id"`
	Path      string `json:"path"`
	Copy      string `json:"relative_to_state"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256"`
}

// InspectTrash verifies bytes without writing to the original project.
// An owner can still find their copy after upgrading or revoking a grant.
func (a Access) InspectTrash(ctx context.Context, id string) (TrashInfo, error) {
	var empty TrashInfo
	if !idPattern.MatchString(id) {
		return empty, tooltask.ErrInvalid
	}
	svc, err := a.changeService("inspect", workspace{}, nil)
	if err != nil {
		return empty, err
	}
	defer svc.Store.Close()
	job, err := svc.Store.ComponentJob(ctx, ID, a.Caller, id)
	var req tooltask.Request
	var spec changeSpec
	var out tooltask.Outcome
	if err != nil || job.State != "completed" || job.Tool != "server_delete" || job.Context.Authorization == "" ||
		tooltask.Decode(job.Arguments, &req) != nil || req.Caller != a.Caller || req.TaskID != id || req.Operation != job.Tool || len(req.Resources) != 1 ||
		tooltask.Decode(req.Parameters, &spec) != nil || spec.RestoreID != id || tooltask.Decode(job.Result, &out) != nil ||
		len(out.Artifacts) != 1 || out.Artifacts[0].SHA256 != spec.Expected {
		return empty, tooltask.ErrDenied
	}
	original := workspace{scope: job.Context.Authorization}
	if spec.Directory != nil {
		return a.inspectTree(ctx, original, req, job.PackageDigest, spec, out)
	}
	backup, err := a.openTrash(original, job.PackageDigest, spec, false)
	if err != nil {
		return empty, err
	}
	defer backup.Close()
	if err = checkTrashFile(backup, out.Artifacts[0], ctx.Err); err != nil {
		return empty, err
	}
	name := trashName(original, job.PackageDigest, spec)
	return TrashInfo{Root: req.Resources[0], Path: spec.Path, Copy: filepath.Join("component-tasks", ID, "trash", name), Bytes: out.Artifacts[0].Bytes, SHA256: spec.Expected}, nil
}
