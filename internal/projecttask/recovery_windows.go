package projecttask

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

// Keep names and file identities out of the public receipt. The journal is
// committed in the private task store before the first rename; completion
// removes it atomically with the final receipt.
type publicationRecord struct {
	Move                           *volumeRecord `json:"move,omitempty"`
	CopyStaging                    bool          `json:"copy_staging,omitempty"`
	CopyVersion                    string        `json:"copy_version,omitempty"`
	Temp, Parent, Original, Output string
	TrashID                        string                   `json:"trash_id,omitempty"`
	Purge                          []tooltask.ManifestEntry `json:"purge,omitempty"`
	Artifact                       tooltask.Artifact
	MAC                            []byte
}
type publication struct {
	copyParent        string
	previousCopy      json.RawMessage
	copyVersion       string
	ctx               context.Context
	store             *pluginhost.Store
	caller, task, key string
	trashID           string
	purge             []tooltask.ManifestEntry
	seal              func() error
	checkStage        func(parent, stage *os.File) error
	observe           func(string)
}

func publicationKey(w workspace, req tooltask.Request, binary string, p changeSpec) string {
	return sumJSON([]any{"publication-v1", w.scope, binary, req.Caller, req.TaskID, req.Operation, req.Resources, p})
}
func (r publicationRecord) sign(key string) []byte {
	r.MAC = nil
	raw, _ := json.Marshal(r)
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(raw)
	return mac.Sum(nil)
}
func (j *publication) event(point string) {
	if j.observe != nil {
		j.observe(point)
	}
}

// Unlike identity(), this token remains the same across a rename. Always
// also check the expected current long path, link count and content hash.
func renameToken(f *os.File) (string, error) {
	// On NTFS an incoming file can inherit the previous occupant's
	// creation time. Use FILE_ID_INFO instead of a creation timestamp.
	var info struct {
		Volume uint64
		File   [16]byte
	}
	if windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileIdInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))) != nil || info.File == [16]byte{} {
		return "", tooltask.ErrDenied
	}
	return sumJSON(info), nil
}

func (j *publication) persist(r publicationRecord) error {
	job, err := j.store.ComponentJob(j.ctx, ID, j.caller, j.task)
	if err != nil {
		return err
	}
	r.MAC = r.sign(j.key)
	raw, e := json.Marshal(r)
	if e != nil {
		return e
	}
	if len(j.previousCopy) == 0 {
		err = j.store.PrepareComponentRecovery(j.ctx, job, raw)
	} else {
		err = j.store.AdvanceComponentRecovery(j.ctx, job, j.previousCopy, raw)
	}
	if err == nil && r.CopyStaging {
		j.previousCopy = raw
	}
	return err
}

func (j *publication) prepare(parent, old, stage *os.File, temp string, artifact tooltask.Artifact) error {
	if j.checkStage != nil {
		if err := j.checkStage(parent, stage); err != nil {
			return err
		}
	}
	r := publicationRecord{CopyVersion: j.copyVersion, Temp: temp, Artifact: artifact, TrashID: j.trashID, Purge: j.purge}
	var err error
	if r.Parent, err = renameToken(parent); err != nil {
		return err
	}
	if r.Output, err = renameToken(stage); err != nil {
		return err
	}
	if old != nil {
		if r.Original, err = renameToken(old); err != nil {
			return err
		}
	}
	if err = j.persist(r); err != nil {
		return err
	}
	if j.seal != nil {
		if err = j.seal(); err != nil {
			return err
		}
	}
	j.event("prepared")
	return nil
}

// Recovery is explicit and confined to an already authorized job. Merely
// asking for status, cancelling, or resending its ID never changes files.
func (a Access) recoverPublication(ctx context.Context, w workspace, control tooltask.Request, svc tooltask.Service) tooltask.Receipt {
	control.Action = "status"
	status := func() tooltask.Receipt { return svc.Run(ctx, control) }
	prior := status()
	if prior.State != "in_progress_or_unknown" && prior.State != "needs_review" {
		return prior
	}
	job, err := svc.Store.ComponentJob(ctx, ID, a.Caller, control.TaskID)
	var req tooltask.Request
	var p changeSpec
	if err != nil || tooltask.Decode(job.Arguments, &req) != nil || !validChangeRoots(req) || tooltask.Decode(req.Parameters, &p) != nil || !isRelocation(req.Operation) && req.Operation != "server_copy" && req.Operation != "server_write" && req.Operation != "server_edit" && req.Operation != "server_delete" && req.Operation != "server_restore" {
		return prior
	}
	raw, err := svc.Store.ComponentRecovery(ctx, job)
	var r publicationRecord
	if err != nil || tooltask.Decode(raw, &r) != nil || !hmac.Equal(r.MAC, r.sign(publicationKey(w, req, svc.Digest, p))) {
		return status()
	}
	if req.Operation == "server_copy" && (r.Artifact.SHA256 != p.Expected || r.Original != "") {
		return status()
	}
	g, ok := w.roots[req.Resources[len(req.Resources)-1]]
	if !ok {
		return status()
	}
	if req.Operation == "server_move" && r.Move != nil {
		a.recoverVolumeMove(ctx, w, svc, job, req, p, r, prior.Progress)
		return status()
	}
	if isRelocation(req.Operation) {
		a.recoverRelocation(ctx, w, svc, job, req, p, r)
		return status()
	}
	if p.Permanent {
		a.recoverPurge(ctx, w, svc, job, req, g, p, r, prior.Progress)
		return status()
	}
	if p.Directory != nil && req.Operation == "server_copy" {
		a.recoverCopyTree(ctx, w, svc, job, req, g, p, r)
		return status()
	}
	if p.Directory != nil {
		a.recoverTree(ctx, w, svc, job, req, g, p, r)
		return status()
	}
	if req.Operation == "server_delete" {
		a.recoverDeletion(ctx, w, svc, job, g, p, r)
		return status()
	}
	if !strings.HasPrefix(r.Temp, stagingPrefix) || !idPattern.MatchString(strings.TrimPrefix(r.Temp, stagingPrefix)) {
		return status()
	}
	var finish func(bool) error
	if req.Operation == "server_restore" {
		backup, e := a.openTrash(w, svc.Digest, p, false)
		if e != nil && !errors.Is(e, errMissing) {
			return status()
		}
		if backup != nil {
			defer backup.Close()
			if id, e := renameToken(backup); e != nil || id != r.TrashID || checkTrashFile(backup, r.Artifact, func() error { return a.checkRevision(ctx, w.revision) }) != nil {
				return status()
			}
		}
		finish = func(published bool) error {
			// Never discard a verified stage if the private copy vanished.
			if !published && backup == nil {
				return errRecovery
			}
			if published && backup != nil {
				return discardPinned(backup)
			}
			return nil
		}
	}
	if p.transferSpec() != nil {
		reconcile, release, e := a.lockRecoveryUpload(w, req, svc.Digest, g, p)
		if e != nil {
			return status()
		}
		defer release()
		finish = reconcile
	}

	dir, err := g.openDir(path.Dir(p.Path))
	if err != nil {
		return status()
	}
	defer dir.Close()
	parent, err := workspacefs.OpenDirectory(dir, ".")
	if err != nil {
		return status()
	}
	defer parent.Close()
	parentPath := filepath.Dir(filepath.Join(g.Path, filepath.FromSlash(p.Path)))
	if id, e := renameToken(parent); e != nil || id != r.Parent {
		return status()
	}
	check := func() error { return a.checkRevision(ctx, w.revision) }
	open := func(name string) (*os.File, string, error) {
		f, e := relativeFile(parent, name, false)
		if errors.Is(e, errMissing) {
			return nil, "", nil
		}
		if e != nil {
			return nil, "", e
		}
		if _, e = identity(f, filepath.Join(parentPath, name)); e != nil || !canReplace(f, f) {
			f.Close()
			return nil, "", errRecovery
		}
		token, e := renameToken(f)
		if e != nil {
			f.Close()
			return nil, "", e
		}
		return f, token, nil
	}
	matches := func(f *os.File, expected string) bool {
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() {
			return false
		}
		hash, e := pinnedSHA256(f, st.Size(), check)
		return e == nil && hash == expected
	}
	name := path.Base(p.Path)
	target, tid, err := open(name)
	if err != nil {
		return status()
	}
	if target != nil {
		defer target.Close()
	}
	stage, sid, err := open(r.Temp)
	if err != nil {
		return status()
	}
	if stage != nil {
		defer stage.Close()
	}
	backup, bid, err := open(r.Temp + "-original")
	if err != nil {
		return status()
	}
	if backup != nil {
		defer backup.Close()
		if bid != r.Original || !matches(backup, p.Expected) {
			return status()
		}
	}
	published := target != nil && tid == r.Output
	switch {
	case published:
		if stage != nil || !matches(target, r.Artifact.SHA256) || backup != nil && !canReplace(backup, target) {
			return status()
		}
	case stage == nil || sid != r.Output || !matches(stage, r.Artifact.SHA256):
		return status()
	case target != nil:
		if tid != r.Original || backup != nil || !matches(target, p.Expected) {
			return status()
		}
	case r.Original != "" && backup == nil:
		return status()
	}
	// Preflight can take a long time. Lock only after hashing. Pinned handles
	// protect existing objects; restoring into an empty slot is no-replace.
	unlock, err := a.lockChanges()
	if err != nil {
		return status()
	}
	defer unlock()
	// Hashing and lock acquisition can outlive the host login. Confirm
	// after preflight and before touching the original or its backup.
	if w.confirmPublication != nil && w.confirmPublication() != nil {
		return status()
	}
	// Even on a conflict, return only the latest durable receipt.
	_ = a.withRegistry(false, func(_ string, current registry) error {
		if ctx.Err() != nil || sumJSON(current) != w.revision {
			return tooltask.ErrChanged
		}
		if _, e := identity(parent, parentPath); e != nil {
			return e
		}
		live, e := svc.Store.ComponentJob(ctx, ID, a.Caller, req.TaskID)
		if e != nil || live.ID != job.ID || live.Revision != job.Revision {
			return errRecovery
		}
		if target == nil {
			if _, e := dir.Lstat(name); !os.IsNotExist(e) {
				return errRecovery
			}
		}
		out := tooltask.Outcome{Progress: prior.Progress}
		if published {
			if backup != nil && discardPinned(backup) != nil {
				return errRecovery
			}
			out.Progress.Processed = out.Progress.Total
			out.Artifacts = []tooltask.Artifact{r.Artifact}
		} else {
			if backup != nil {
				if e = renameExclusive(parent, backup, name); e != nil {
					return e
				}
			}
			out.ErrorCode = "not_published"
		}
		if finish != nil {
			if e = finish(published); e != nil {
				return e
			}
		}
		result, _ := json.Marshal(out)
		if published {
			_, e = svc.Store.CompleteJob(ctx, job.ID, job.Revision, nil, result)
		} else {
			// Retain the stage as evidence until the rollback is durable.
			_, e = svc.Store.FailJob(ctx, job.ID, job.Revision, result)
			if e == nil {
				_ = discardPinned(stage)
			}
		}
		return e
	})
	return status()
}

// Match the upload as well as the destination. A rollback reopens only the
// previous confirmed prefix. A verified publication closes the transfer.
func (a Access) lockRecoveryUpload(w workspace, req tooltask.Request, binary string, g selectedRoot, p changeSpec) (func(bool) error, func(), error) {
	u := p.transferSpec()
	folder, err := a.uploadFolder(u.ID)
	if err != nil {
		return nil, nil, err
	}
	dir, err := workspacefs.OpenPath(folder)
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	parent, err := workspacefs.OpenDirectory(dir, ".")
	if err != nil {
		return nil, nil, err
	}
	if _, err = identity(parent, folder); err != nil {
		parent.Close()
		return nil, nil, err
	}
	unlock, err := hostfile.Lock(filepath.Join(folder, "transfer.lock"))
	if err != nil {
		parent.Close()
		return nil, nil, err
	}
	release := func() { unlock(); parent.Close() }
	binding := uploadBinding(w, req, binary, g, p)
	pos, err := readPosition(parent, folder, w.scope, binding)
	if errors.Is(err, errClosed) {
		return func(published bool) error {
			if !published {
				return errRecovery
			}
			return nil
		}, release, nil
	}
	if err != nil && !errors.Is(err, errRecovery) || !pos.matches(p) {
		release()
		return nil, nil, errRecovery
	}
	return func(published bool) error {
		if !published {
			pos.Sealed = false
			return pos.save(folder, w.scope)
		}
		f, e := relativeFile(parent, "payload", false)
		if e == nil {
			defer f.Close()
			id, e := identity(f, filepath.Join(folder, "payload"))
			if e != nil || id != pos.Identity || discardPinned(f) != nil {
				return errRecovery
			}
		} else if !errors.Is(e, errMissing) {
			return e
		}
		return (uploadPosition{Binding: binding, Closed: true}).save(folder, w.scope)
	}, release, nil
}
