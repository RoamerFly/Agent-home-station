package projecttask

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
)

// Permanent grants are independent of recycle rights, including recursion.
// Legacy CLI grants remain valid only outside the guarded station protocol.
func (g selectedRoot) permanentAllowed(file, recursive, guarded bool) bool {
	has := func(right string) bool { return slices.Contains(g.Allow, right) }
	if !has("read") {
		return false
	}
	legacy := !guarded && has("delete") && has("permanent")
	if file {
		return !recursive && (has("permanent_file") || legacy)
	}
	return has("list") && (has("permanent_directory") && (!recursive || has("permanent_recursive")) || legacy && (!recursive || has("recursive")))
}

// Approval of a recoverable move never authorizes an irreversible unlink.
// Bind the preview to this grant, caller, path and every object identity.
func (t treeSnapshot) confirmation(scope, root, name, parent string, recursive bool) string {
	return sumJSON([]any{"permanent-v1", scope, root, name, parent, recursive, t.items})
}

func (s treeSlot) openTarget(file, mutable bool) (*os.File, error) {
	if !file {
		return s.open(mutable)
	}
	if err := s.valid(); err != nil {
		return nil, err
	}
	access := uint32(windows.GENERIC_READ | windows.SYNCHRONIZE)
	if mutable {
		access |= windows.DELETE
	}
	f, e := openPinned(s.parent, filepath.Base(s.full), access, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE)
	if e != nil {
		return nil, e
	}
	if _, e = identity(f, s.full); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}

func (a Access) purgeLock(id string, nonblocking bool) (func(), error) {
	scope, err := a.scope()
	if err != nil {
		return nil, err
	}
	state, err := a.statePath()
	if err != nil {
		return nil, err
	}
	lock := hostfile.Lock
	if nonblocking {
		lock = hostfile.TryLock
	}
	return lock(filepath.Join(state, "component-tasks", ID, "changes", scope, "purge-"+sumJSON(id)+".lock"))
}

func (p changeSpec) recursive() bool { return p.Directory != nil && p.Directory.Recursive }
func (p changeSpec) itemCount() int {
	if p.Directory != nil {
		return p.Directory.Entries
	}
	return 1
}

func (t treeSnapshot) matchesPurge(scope, root, parent string, p changeSpec) bool {
	if len(t.items) != p.itemCount() || t.items[0].Directory != (p.Directory != nil) || t.confirmation(scope, root, p.Path, parent, p.recursive()) != p.Confirmation {
		return false
	}
	if p.Directory == nil {
		return t.items[0].SHA256 == p.Expected
	}
	return t.artifact(scope, root, p.Path, parent, p.recursive()).SHA256 == p.Expected
}

// A partial result can only point to a new read-only preview. Blindly
// applying the old manifest to what now occupies the path is unsafe.
func purgeContinuation(p changeSpec, reason string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"reason": reason, "action": "query", "operation": "server_delete_preview",
		"parameters": map[string]any{"path": p.Path, "permanent": true, "file": p.Directory == nil, "recursive": p.recursive()}})
	return raw
}

func purgeVersion(f *os.File, full string, item tooltask.ManifestEntry) error {
	return matchTreeVersion(f, full, item, false)
}
func matchTreeVersion(f *os.File, full string, item tooltask.ManifestEntry, copySource bool) error {
	if _, e := identity(f, full); e != nil {
		return e
	}
	token, e := renameToken(f)
	acl := fileSecurity(f)
	if e != nil || acl == "" || sumJSON([]string{token, acl}) != item.Version {
		return tooltask.ErrChanged
	}
	if item.Directory {
		if !plainDirectory(f) {
			return errTreeBlocked
		}
	} else if !treeFileAllowed(f, copySource) {
		return errTreeBlocked
	}
	return nil
}

// Purge visits only the original manifest in reverse preorder. Parents
// remain pinned while opening children by a single component. A directory
// must be empty at the OS disposition call, including any concurrent adds.
func (a Access) purge(w workspace, req tooltask.Request, g selectedRoot, p changeSpec, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication) error {
	out.Progress = tooltask.Progress{Unit: "entries", Total: int64(p.itemCount())}
	check := func() error { return checkpoint(out.Progress) }
	slot, err := g.projectTree(p.Path)
	if err != nil {
		return err
	}
	defer slot.parent.Close()
	parent, err := renameToken(slot.parent)
	if err != nil {
		return err
	}
	target, err := slot.openTarget(p.Directory == nil, true)
	if err != nil {
		return err
	}
	defer target.Close()
	t, err := scanTarget(target, slot.full, p.Directory != nil, p.recursive(), func(int) error { return check() })
	if err != nil {
		return err
	}
	if !t.matchesPurge(w.scope, req.Resources[0], parent, p) {
		return tooltask.ErrChanged
	}
	j.purge = t.items
	err = commit(func() error {
		return j.prepare(slot.parent, nil, target, "", tooltask.Artifact{Ref: parent, Bytes: t.bytes, SHA256: p.Expected})
	})
	if err != nil {
		return err
	}
	return removeVerified(slot, target, t, out, check, commit, j)
}

// Both permanent deletion and a verified cross-volume move remove only
// the original entries, in reverse manifest order, recording each effect.
func removeVerified(slot treeSlot, target *os.File, t treeSnapshot, out *tooltask.Outcome, check func() error, commit func(func() error) error, j *publication) error {
	children := make(map[string][]int)
	for i, item := range t.items {
		if i > 0 {
			dir := path.Dir(item.Path)
			children[dir] = append(children[dir], i)
		}
	}
	var visit func(treeSlot, *os.File, int) error
	visit = func(s treeSlot, f *os.File, index int) error {
		item := t.items[index]
		if e := purgeVersion(f, s.full, item); e != nil {
			return e
		}
		if item.Directory {
			ids := children[item.Path]
			for i := len(ids) - 1; i >= 0; i-- {
				child := t.items[ids[i]]
				next := treeSlot{parent: f, full: filepath.Join(s.full, path.Base(child.Path))}
				handle, e := next.openTarget(!child.Directory, true)
				if e != nil {
					return e
				}
				e = visit(next, handle, ids[i])
				handle.Close()
				if e != nil {
					return e
				}
			}
		} else {
			e := checkTrashFile(f, tooltask.Artifact{Bytes: item.Bytes, SHA256: item.SHA256}, check)
			if e != nil {
				return e
			}
		}
		if index != len(t.items)-1-len(out.Manifest) {
			return tooltask.ErrChanged
		}
		e := commit(func() error {
			if s.valid() != nil {
				return tooltask.ErrChanged
			}
			if err := purgeVersion(f, s.full, item); err != nil {
				return err
			}
			if err := discardPinned(f); err != nil {
				if errors.Is(err, windows.STATUS_DIRECTORY_NOT_EMPTY) {
					return errNotEmpty
				}
				return err
			}
			if f.Close() != nil || !s.absent() {
				return errRecovery
			}
			j.event("purge_unlinked")
			// The next item is never touched until this verified removal is
			// durable. The immutable list lives in the journal, so each checkpoint
			// only needs the length of its confirmed suffix.
			durable, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			job, err := j.store.ComponentJob(durable, ID, j.caller, j.task)
			if err != nil {
				return errRecovery
			}
			next := out.Progress
			next.Processed++
			raw, _ := json.Marshal(tooltask.Outcome{Progress: next})
			if _, err = j.store.CheckpointComponent(durable, job.ID, job.Revision, raw, false); err != nil {
				return errRecovery
			}
			out.Progress = next
			out.Manifest = append(out.Manifest, item)
			return nil
		})
		if e == nil {
			j.event("purge_confirmed")
		}
		return e
	}
	return visit(slot, target, 0)
}

// Reconstruct the preflight order to verify the returned manifest against
// the caller's preview, and independently check absence on fresh success.
func verifyPurge(w workspace, req tooltask.Request, g selectedRoot, p changeSpec, r tooltask.Receipt) error {
	slot, err := g.projectTree(p.Path)
	if err != nil {
		return err
	}
	defer slot.parent.Close()
	parent, err := renameToken(slot.parent)
	if err != nil || !slot.absent() || r.Progress.Processed != int64(p.itemCount()) || len(r.Artifacts) != 0 {
		return tooltask.ErrChanged
	}
	t := treeSnapshot{items: slices.Clone(r.Manifest)}
	slices.Reverse(t.items)
	if !t.matchesPurge(w.scope, req.Resources[0], parent, p) {
		return tooltask.ErrChanged
	}
	return nil
}

func confirmedPurge(items []tooltask.ManifestEntry, count int64) []tooltask.ManifestEntry {
	confirmed := slices.Clone(items[len(items)-int(count):])
	slices.Reverse(confirmed)
	return confirmed
}

// The temporary journal is private. Only project-relative entries already
// confirmed by a durable checkpoint may appear in an in-flight receipt.
func (a Access) purgeProgress(ctx context.Context, w workspace, svc tooltask.Service, r tooltask.Receipt) tooltask.Receipt {
	if r.Operation != "server_delete" || r.State != "in_progress_or_unknown" && r.State != "needs_review" {
		return r
	}
	var p changeSpec
	if tooltask.Decode(r.Effective, &p) != nil || !p.Permanent {
		return r
	}
	job, e := svc.Store.ComponentJob(ctx, ID, a.Caller, r.TaskID)
	if e != nil {
		return r
	}
	items, e := purgeJournal(ctx, svc.Store, job, w, svc.Digest, p)
	if e != nil || r.Progress.Processed < 0 || r.Progress.Processed > int64(len(items)) {
		return r
	}
	r.Manifest = confirmedPurge(items, r.Progress.Processed)
	return r
}

func purgeJournal(ctx context.Context, store *pluginhost.Store, job pluginhost.Job, w workspace, binary string, p changeSpec) ([]tooltask.ManifestEntry, error) {
	var r publicationRecord
	var req tooltask.Request
	raw, e := store.ComponentRecovery(ctx, job)
	if e != nil || tooltask.Decode(job.Arguments, &req) != nil || tooltask.Decode(raw, &r) != nil || len(r.Purge) != p.itemCount() ||
		!hmac.Equal(r.MAC, r.sign(publicationKey(w, req, binary, p))) {
		return nil, tooltask.ErrChanged
	}
	return r.Purge, nil
}

// A vanished name alone cannot prove which process removed it. Require
// the durable count and an exact match of all remaining entries. Recovery
// may close a receipt but never resumes a destructive traversal.
func (a Access) recoverPurge(ctx context.Context, w workspace, svc tooltask.Service, job pluginhost.Job, req tooltask.Request, g selectedRoot, p changeSpec, r publicationRecord, progress tooltask.Progress) {
	unlock, e := a.purgeLock(req.TaskID, true)
	if e != nil {
		return
	}
	defer unlock()
	if progress.Unit != "entries" || progress.Total != int64(len(r.Purge)) || progress.Processed < 0 || progress.Processed > progress.Total || len(r.Purge) != p.itemCount() {
		return
	}
	slot, e := g.projectTree(p.Path)
	if e != nil {
		return
	}
	defer slot.parent.Close()
	if parent, e := renameToken(slot.parent); e != nil || parent != r.Parent {
		return
	}
	if w.confirmPublication != nil {
		if !g.permanentAllowed(p.Directory == nil, p.recursive(), true) || w.confirmPublication() != nil {
			return
		}
	}
	remain := len(r.Purge) - int(progress.Processed)
	if remain == 0 {
		if !slot.absent() {
			return
		}
	} else {
		f, e := slot.openTarget(p.Directory == nil, false)
		if e != nil {
			return
		}
		defer f.Close()
		current, e := scanTarget(f, slot.full, p.Directory != nil, p.recursive(), func(int) error { return a.checkRevision(ctx, w.revision) })
		if e != nil || !slices.Equal(current.items, r.Purge[:remain]) {
			return
		}
	}
	gate, e := a.lockChanges()
	if e != nil {
		return
	}
	defer gate()
	_ = a.withRegistry(false, func(_ string, now registry) error {
		if ctx.Err() != nil || sumJSON(now) != w.revision || slot.valid() != nil || remain == 0 && !slot.absent() {
			return errRecovery
		}
		out := tooltask.Outcome{Progress: progress, Manifest: confirmedPurge(r.Purge, progress.Processed)}
		if progress.Processed == 0 {
			out.ErrorCode = "not_deleted"
			raw, _ := json.Marshal(out)
			_, e := svc.Store.FailJob(ctx, job.ID, job.Revision, raw)
			return e
		}
		if remain > 0 {
			out.Continuation = purgeContinuation(p, "interrupted")
		}
		raw, _ := json.Marshal(out)
		_, e := svc.Store.CompleteJob(ctx, job.ID, job.Revision, nil, raw)
		return e
	})
}

// PermanentReport exposes only the original intent and confirmed effects,
// never a renewed grant or an instruction to continue deleting.
type PermanentReport struct {
	Root      string                   `json:"root_id"`
	Path      string                   `json:"path"`
	State     string                   `json:"state"`
	Progress  tooltask.Progress        `json:"progress"`
	Confirmed []tooltask.ManifestEntry `json:"confirmed"`
}

// InspectPermanent is only available to the local owner CLI. It reads the
// original ledger even after withdrawal of access to the project itself.
func (a Access) InspectPermanent(ctx context.Context, id string) (PermanentReport, error) {
	var empty PermanentReport
	if !idPattern.MatchString(id) {
		return empty, tooltask.ErrInvalid
	}
	svc, e := a.changeService("inspect", workspace{}, nil)
	if e != nil {
		return empty, e
	}
	defer svc.Store.Close()
	job, e := svc.Store.ComponentJob(ctx, ID, a.Caller, id)
	var req tooltask.Request
	var p changeSpec
	var out tooltask.Outcome
	if e != nil || job.Tool != "server_delete" || job.Context.Authorization == "" || tooltask.Decode(job.Arguments, &req) != nil ||
		req.Caller != a.Caller || req.TaskID != id || req.Operation != job.Tool || len(req.Resources) != 1 || tooltask.Decode(req.Parameters, &p) != nil || !p.Permanent ||
		len(job.Result) > 0 && tooltask.Decode(job.Result, &out) != nil {
		return empty, tooltask.ErrDenied
	}
	state := job.State
	if state == "submitting" || state == "needs_review" {
		if state == "submitting" {
			state = "in_progress_or_unknown"
		}
		if out.Progress.Processed > 0 {
			items, e := purgeJournal(ctx, svc.Store, job, workspace{scope: job.Context.Authorization}, job.PackageDigest, p)
			if e != nil || out.Progress.Processed > int64(len(items)) {
				return empty, tooltask.ErrChanged
			}
			out.Manifest = confirmedPurge(items, out.Progress.Processed)
		}
	} else if state == "completed" && len(out.Continuation) > 0 {
		state = "partial"
	}
	if out.Progress.Processed != int64(len(out.Manifest)) {
		return empty, tooltask.ErrChanged
	}
	return PermanentReport{Root: req.Resources[0], Path: p.Path, State: state, Progress: out.Progress, Confirmed: out.Manifest}, nil
}
