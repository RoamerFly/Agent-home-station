package projecttask

import (
	"context"
	"crypto/hmac"
	"path/filepath"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

// Owner-only operation. Caller/session select the
// original private ledger; they never reopen access to the project.
type CleanupPreview struct {
	Bytes        int64  `json:"bytes"`
	Confirmation string `json:"confirmation,omitempty"`
	Removed      bool   `json:"removed"`
}

func (a Access) CleanupUpload(ctx context.Context, id, confirmation string) (CleanupPreview, error) {
	return a.cleanupUpload(ctx, id, confirmation, nil)
}

type cleanupGuard struct {
	first, scope string
	check        func() bool
}

func (a Access) cleanupUpload(ctx context.Context, id, confirmation string, guard *cleanupGuard) (CleanupPreview, error) {
	var result CleanupPreview
	if !idPattern.MatchString(id) {
		return result, tooltask.ErrInvalid
	}
	folder, err := a.uploadFolder(id)
	if err != nil {
		return result, err
	}
	dir, err := workspacefs.OpenPath(folder)
	if err != nil {
		return result, tooltask.ErrDenied
	}
	defer dir.Close()
	parent, err := workspacefs.OpenDirectory(dir, ".")
	if err != nil {
		return result, tooltask.ErrDenied
	}
	defer parent.Close()
	if _, err = identity(parent, folder); err != nil {
		return result, err
	}
	unlock, err := hostfile.TryLock(filepath.Join(folder, "transfer.lock"))
	if err != nil {
		return result, tooltask.ErrDenied
	}
	defer unlock()
	pos, err := loadPosition(parent, folder)
	if err != nil || pos.Sealed || pos.Closed || !idPattern.MatchString(pos.FirstTask) {
		return result, tooltask.ErrDenied
	}
	// The original job, not today's grants, authenticates the orphaned
	// checkpoint. The only removable file is its pinned private payload.
	service, err := a.changeService("cleanup", workspace{}, nil)
	if err != nil {
		return result, err
	}
	defer service.Store.Close()
	job, err := service.Store.ComponentJob(ctx, ID, a.Caller, pos.FirstTask)
	var req tooltask.Request
	var p changeSpec
	if err != nil || (guard != nil && guard.first != job.ID) || job.Context.Authorization == "" || !hmac.Equal(pos.MAC, pos.sign(job.Context.Authorization)) ||
		tooltask.Decode(job.Arguments, &req) != nil || req.Caller != a.Caller || req.TaskID != pos.FirstTask || req.Tool != ID ||
		tooltask.Decode(req.Parameters, &p) != nil || p.transferSpec() == nil || p.transferSpec().ID != id {
		return result, tooltask.ErrDenied
	}
	f, err := relativeFile(parent, "payload", false)
	if err != nil {
		return result, tooltask.ErrDenied
	}
	defer f.Close()
	current, err := identity(f, filepath.Join(folder, "payload"))
	if err != nil || current != pos.Identity || !canReplace(f, f) {
		return result, tooltask.ErrDenied
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return result, tooltask.ErrDenied
	}
	digest, err := pinnedSHA256(f, st.Size(), ctx.Err)
	if err != nil {
		return result, err
	}
	change, err := fileChangeTime(f)
	if err != nil {
		return result, err
	}
	token := sumJSON([]any{"cleanup-v1", job.ID, pos.MAC, current, st.Size(), change, digest})
	if guard != nil {
		token = sumJSON([]string{"retired-upload-v1", guard.scope, token})
	}
	if confirmation == "" {
		return CleanupPreview{Bytes: st.Size(), Confirmation: token}, nil
	}
	if token != confirmation || ctx.Err() != nil {
		return result, tooltask.ErrChanged
	}
	if guard != nil && (!guard.check() || ctx.Err() != nil) {
		return result, tooltask.ErrDenied
	}
	if discardPinned(f) != nil {
		return result, errRecovery
	}
	if err = (uploadPosition{Binding: pos.Binding, Closed: true}).save(folder, job.Context.Authorization); err != nil {
		return result, errRecovery
	}
	return CleanupPreview{Bytes: st.Size(), Removed: true}, nil
}
