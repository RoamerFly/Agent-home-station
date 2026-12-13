package projecttask

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
)

// The destination volume assigns new file IDs and permissions. Keep the
// original manifest separate from the proof of the published copy.
type volumeRecord struct {
	SourceParent  string
	SourceVersion string
	Start         int64
	Items         []tooltask.ManifestEntry `json:"items,omitempty"`
}

type pinnedMoveTarget struct {
	handles []*os.File
	tree    treeSnapshot
}

func (d *pinnedMoveTarget) close() {
	for _, h := range d.handles {
		h.Close()
	}
}

func (m relocation) pinTarget(p changeSpec, r publicationRecord, check func(int) error) (pinnedMoveTarget, error) {
	var d pinnedMoveTarget
	f, e := m.to.openTarget(p.Directory == nil, false)
	if e != nil {
		return d, e
	}
	d.tree, e = inspectPinned(f, m.to.full, p.Directory != nil, p.recursive(), false, check, &d.handles)
	d.handles = append(d.handles, f)
	if e == nil {
		a, err := relocationArtifact(d.tree, p)
		if err != nil || a != r.Artifact || d.tree.rootID != r.Output || copyPrefix(d.tree.items) != r.CopyVersion {
			e = tooltask.ErrChanged
		}
	}
	if e != nil {
		d.close()
		return pinnedMoveTarget{}, e
	}
	return d, nil
}

func (m relocation) stillValid() bool { return m.from.valid() == nil && m.to.valid() == nil }

func (m relocation) sourceProof(items []tooltask.ManifestEntry) string {
	return sumJSON([]any{"move-remaining-v1", m.sourceParent, m.targetParent, items})
}

// Never infer source removal from the mere existence of a valid copy.
// A partial receipt is also the authority for a fresh, explicitly submitted
// continuation. A status/recovery query never resumes removing originals.
func (m relocation) moveOutcome(p changeSpec, task string, r publicationRecord, target treeSnapshot, count int64) tooltask.Outcome {
	n := p.itemCount()
	remain := n - int(count)
	move := &tooltask.MoveStatus{TargetVerified: true, Remaining: remain, SourceState: "removed"}
	out := tooltask.Outcome{Move: move, Manifest: target.items, Artifacts: []tooltask.Artifact{r.Artifact}, Progress: tooltask.Progress{Unit: "entries", Total: int64(n), Processed: count}}
	if remain > 0 {
		move.SourceState = "partial"
		if count == 0 {
			move.SourceState = "retained"
		}
		move.Proof = m.sourceProof(r.Move.Items[:remain])
		next := map[string]any{"source": p.Source, "path": p.Path, "resource_version": p.ResourceVersion, "expected_sha256": p.Expected, "resume_from": task}
		if p.Directory != nil {
			next["directory"] = p.Directory
		}
		out.Continuation, _ = json.Marshal(next)
	}
	return out
}

func (a Access) moveAcrossVolumes(w workspace, m relocation, p changeSpec, source *os.File, before treeSnapshot, artifact tooltask.Artifact, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication) (err error) {
	check := func(int) error { return checkpoint(out.Progress) }
	temp := stagingPrefix + rand.Text()
	st := stagedTree{root: treeSlot{parent: m.to.parent, full: filepath.Join(filepath.Dir(m.to.full), temp)}}
	st.handle, err = st.root.createCopyEntry(p.Directory != nil)
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			if st.discard() != nil {
				err = errRecovery
			}
			st.handle.Close()
		}
	}()
	move := &volumeRecord{SourceParent: m.sourceParent, SourceVersion: copyPrefix(before.items)}
	r := publicationRecord{Temp: temp, Parent: m.targetParent, Move: move, Artifact: artifact, CopyStaging: true}
	if r.Output, err = renameToken(st.handle); err != nil {
		return err
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	logged := 0
	err = st.fill(m.from, source, before.items, nil, 0, func(n int) error {
		if e := check(n); e != nil {
			return e
		}
		if n > logged {
			if e := enc.Encode(st.created[n-1]); e != nil {
				return e
			}
			r.CopyVersion = hex.EncodeToString(h.Sum(nil))
			if e := j.persist(r); e != nil {
				return e
			}
			logged = n
			j.event("move_staged")
		}
		return nil
	})
	if err != nil {
		return err
	}
	staged, e := scanTarget(st.handle, st.root.full, p.Directory != nil, p.recursive(), check)
	if e != nil {
		return e
	}
	verified, e := relocationArtifact(staged, p)
	if e != nil || verified != artifact || !slices.Equal(staged.items, st.created) {
		return tooltask.ErrChanged
	}
	r.CopyStaging = false
	move.Items = before.items
	err = commit(func() error {
		if !m.stillValid() || st.root.valid() != nil {
			return tooltask.ErrChanged
		}
		if !m.to.absent() {
			return errExists
		}
		if e := matchTreeVersion(source, m.from.full, before.items[0], false); e != nil {
			return e
		}
		if _, e := identity(st.handle, st.root.full); e != nil {
			return e
		}
		if e := j.persist(r); e != nil {
			return e
		}
		j.event("prepared")
		if e := renameExclusive(m.to.parent, st.handle, filepath.Base(m.to.full)); e != nil {
			return e
		}
		published = true
		return nil
	})
	if err != nil {
		return err
	}
	if st.handle.Close() != nil {
		return errRecovery
	}
	j.event("move_published")
	return a.finishVolumeMove(w, m, p, source, r, out, checkpoint, commit, j)
}

func (a Access) finishVolumeMove(w workspace, m relocation, p changeSpec, source *os.File, r publicationRecord, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication) error {
	// A cancellation after publication must not hide the verified target.
	// Check authority while reconstructing the receipt, then check cancel
	// at the gate before touching any source entry.
	valid := func(int) error { return a.checkRevision(j.ctx, w.revision) }
	d, e := m.pinTarget(p, r, valid)
	if e != nil {
		if r.Temp == "" {
			return tooltask.ErrChanged
		}
		return errRecovery
	}
	defer d.close()
	remaining, e := scanTarget(source, m.from.full, p.Directory != nil, p.recursive(), valid)
	if e != nil || !slices.Equal(remaining.items, r.Move.Items) || !m.stillValid() {
		if r.Temp == "" {
			return tooltask.ErrChanged
		}
		return errRecovery
	}
	if r.Temp == "" {
		// This is a fresh continuation. Bind it only after both the
		// existing destination and remaining original have matched.
		if e = commit(func() error { return j.persist(r) }); e != nil {
			return e
		}
	}
	j.event("move_verified")
	e = removeVerified(m.from, source, remaining, out, func() error { return checkpoint(out.Progress) }, func(fn func() error) error {
		return commit(func() error {
			if !m.stillValid() {
				return tooltask.ErrChanged
			}
			return fn()
		})
	}, j)
	if errors.Is(e, errRecovery) {
		return errRecovery
	}
	// Reconcile a stop only against the exact unprocessed prefix. Never
	// silently extend the plan to a new file or a replacement directory.
	if out.Progress.Processed < out.Progress.Total {
		source.Close()
		current, err := m.from.openTarget(p.Directory == nil, false)
		if err != nil {
			return errRecovery
		}
		defer current.Close()
		left, err := scanTarget(current, m.from.full, p.Directory != nil, p.recursive(), valid)
		if err != nil || !slices.Equal(left.items, r.Move.Items[:out.Progress.Total-out.Progress.Processed]) {
			return errRecovery
		}
	} else if !m.from.absent() {
		return errRecovery
	}
	*out = m.moveOutcome(p, j.task, r, d.tree, out.Progress.Processed)
	if e != nil && (errors.Is(e, tooltask.ErrCancelled) || errors.Is(e, context.Canceled)) {
		return e
	}
	if e != nil && len(out.Continuation) == 0 {
		return errRecovery
	}
	return nil
}

func (a Access) resumeVolumeMove(w workspace, req tooltask.Request, binary string, m relocation, p changeSpec, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication) error {
	job, e := j.store.ComponentJob(j.ctx, ID, req.Caller, p.ResumeFrom)
	var original tooltask.Request
	var intent changeSpec
	var prior tooltask.Outcome
	if e != nil || job.Tool != "server_move" || (job.State != "completed" && job.State != "cancelled") || job.Context.Authorization != w.scope || job.PackageDigest != binary ||
		tooltask.Decode(job.Arguments, &original) != nil || original.Operation != job.Tool || original.TaskID != p.ResumeFrom || original.Caller != req.Caller ||
		!slices.Equal(original.Resources, req.Resources) || tooltask.Decode(original.Parameters, &intent) != nil || tooltask.Decode(job.Result, &prior) != nil ||
		prior.Move == nil || !prior.Move.TargetVerified || len(prior.Continuation) == 0 || len(prior.Artifacts) != 1 || len(prior.Manifest) != p.itemCount() {
		return tooltask.ErrDenied
	}
	intent.ResumeFrom = p.ResumeFrom
	if sumJSON(intent) != sumJSON(p) || prior.Move.Remaining <= 0 || prior.Move.Remaining > p.itemCount() || prior.Progress.Processed != int64(p.itemCount()-prior.Move.Remaining) {
		return tooltask.ErrChanged
	}
	var f *os.File
	var t treeSnapshot
	check := func(int) error { return checkpoint(out.Progress) }
	if prior.Progress.Processed == 0 {
		f, t, e = m.openSource(w, req, w.roots[req.Resources[0]], p, check)
	} else {
		// Only a directory may have a partially removed source.
		if p.Directory == nil {
			return tooltask.ErrInvalid
		}
		t, e = m.from.snapshot(p.recursive(), false, check)
		if e == nil {
			f, e = m.from.open(true)
		}
	}
	if e != nil {
		return e
	}
	defer f.Close()
	if len(t.items) != prior.Move.Remaining || m.sourceProof(t.items) != prior.Move.Proof {
		return tooltask.ErrChanged
	}
	if e = matchTreeVersion(f, m.from.full, t.items[0], false); e != nil {
		return e
	}
	dst, e := m.to.openTarget(p.Directory == nil, false)
	if e != nil {
		return e
	}
	id, e := renameToken(dst)
	dst.Close()
	if e != nil {
		return e
	}
	r := publicationRecord{Parent: m.targetParent, Output: id, CopyVersion: copyPrefix(prior.Manifest), Artifact: prior.Artifacts[0],
		Move: &volumeRecord{SourceParent: m.sourceParent, SourceVersion: copyPrefix(t.items), Items: t.items, Start: prior.Progress.Processed}}
	out.Progress.Processed = prior.Progress.Processed
	return a.finishVolumeMove(w, m, p, f, r, out, checkpoint, commit, j)
}

func (a Access) recoverVolumeMove(ctx context.Context, w workspace, svc tooltask.Service, job pluginhost.Job, req tooltask.Request, p changeSpec, r publicationRecord, progress tooltask.Progress) {
	unlock, e := a.purgeLock(req.TaskID, true)
	if e != nil {
		return
	}
	defer unlock()
	m, e := relocationPaths(w.roots[req.Resources[0]], w.roots[req.Resources[len(req.Resources)-1]], p, false)
	if e != nil {
		return
	}
	defer m.close()
	if !m.cross || m.sourceParent != r.Move.SourceParent || m.targetParent != r.Parent || r.Artifact.SHA256 != p.Expected ||
		progress.Unit != "entries" || progress.Total != int64(p.itemCount()) || r.Move.Start < 0 || progress.Processed < r.Move.Start || progress.Processed > progress.Total {
		return
	}
	check := func(int) error { return a.checkRevision(ctx, w.revision) }
	remain := int(progress.Total - progress.Processed)
	if remain > 0 {
		f, e := m.from.openTarget(p.Directory == nil, false)
		if e != nil {
			return
		}
		defer f.Close()
		left, e := scanTarget(f, m.from.full, p.Directory != nil, p.recursive(), check)
		if e != nil || len(left.items) != remain {
			return
		}
		if r.CopyStaging {
			if progress.Processed != 0 || copyPrefix(left.items) != r.Move.SourceVersion {
				return
			}
		} else if len(r.Move.Items) < remain || !slices.Equal(left.items, r.Move.Items[:remain]) {
			return
		}
	} else if !m.from.absent() {
		return
	}
	if !r.CopyStaging && (len(r.Move.Items) != int(progress.Total-r.Move.Start) || copyPrefix(r.Move.Items) != r.Move.SourceVersion) {
		return
	}
	var temp treeSlot
	if r.Temp != "" {
		if !strings.HasPrefix(r.Temp, stagingPrefix) || !idPattern.MatchString(strings.TrimPrefix(r.Temp, stagingPrefix)) {
			return
		}
		temp = treeSlot{parent: m.to.parent, full: filepath.Join(filepath.Dir(m.to.full), r.Temp)}
	}
	var cleanup *stagedTree
	var out tooltask.Outcome
	if r.Temp != "" && !temp.absent() {
		if !m.to.absent() || progress.Processed != 0 {
			return
		}
		f, e := temp.openTarget(p.Directory == nil, true)
		if e != nil {
			return
		}
		defer f.Close()
		t, e := scanTarget(f, temp.full, p.Directory != nil, p.recursive(), check)
		if e != nil || t.rootID != r.Output || copyPrefix(t.items) != r.CopyVersion {
			return
		}
		cleanup = &stagedTree{root: temp, handle: f, created: t.items}
		out = tooltask.Outcome{Progress: progress, ErrorCode: "not_published"}
	} else {
		if r.CopyStaging {
			return
		}
		d, e := m.pinTarget(p, r, check)
		if e != nil {
			return
		}
		defer d.close()
		out = m.moveOutcome(p, req.TaskID, r, d.tree, progress.Processed)
	}
	gate, e := a.lockChanges()
	if e != nil {
		return
	}
	e = a.withRegistry(false, func(_ string, now registry) error {
		if ctx.Err() != nil || sumJSON(now) != w.revision || !m.stillValid() || (remain == 0 && !m.from.absent()) {
			return errRecovery
		}
		raw, _ := json.Marshal(out)
		if cleanup != nil {
			if !m.to.absent() {
				return errRecovery
			}
			_, err := svc.Store.FailJob(ctx, job.ID, job.Revision, raw)
			return err
		}
		_, err := svc.Store.CompleteJob(ctx, job.ID, job.Revision, nil, raw)
		return err
	})
	gate()
	if e == nil && cleanup != nil {
		_ = cleanup.discard()
	}
}
