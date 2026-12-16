package projecttask

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

// Only station runs have a retired approval and owner review. Never derive
// a removal target from a program argument, output or a submitted path.
type runCopy struct {
	ID, Name, Identity string
	Denied             bool
	MAC                []byte
}

func (r runCopy) sign(scope string) []byte {
	r.MAC = nil
	raw, _ := json.Marshal(r)
	mac := hmac.New(sha256.New, []byte(scope))
	mac.Write(raw)
	return mac.Sum(nil)
}

func (r runCopy) save(spool, scope string) error {
	r.MAC = r.sign(scope)
	raw, _ := json.Marshal(r)
	return hostfile.WritePrivate(filepath.Join(spool, r.ID+".copy"), raw)
}

var workName = regexp.MustCompile(`^work-[0-9]+$`)

func (r runCopy) matches(base *os.Root) bool {
	if !workName.MatchString(r.Name) {
		return false
	}
	f, e := workspacefs.OpenDirectory(base, r.Name)
	if e != nil {
		return false
	}
	defer f.Close()
	key, e := identity(f, filepath.Join(base.Name(), r.Name))
	return e == nil && key == r.Identity
}

type RunReview struct {
	Status         string `json:"status"`
	Denied         bool   `json:"authorization_lost,omitempty"`
	Exit           *int   `json:"exit_code,omitempty"`
	ProfilePending bool   `json:"profile_pending,omitempty"`
	Copy           string `json:"copy"`
}

func readRunFile(base *os.Root, name string, target any) error {
	f, e := workspacefs.OpenRegular(base, name)
	if e != nil {
		return e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil || len(raw) > 65536 {
		return tooltask.ErrChanged
	}
	return json.Unmarshal(raw, target)
}

// A broker observation never rewrites the owner's ledger or makes a task
// retryable. The broker can outlive its controller briefly after a crash.
func reviewRun(ctx context.Context, spool, id, scope, owner, confirmation string, check func() bool, view *RetiredTask) error {
	unavailable := func() error {
		if confirmation != "" {
			return tooltask.ErrDenied
		}
		return nil
	}
	base, e := workspacefs.OpenPath(spool)
	if e != nil {
		return unavailable()
	}
	defer base.Close()
	var copy runCopy
	if readRunFile(base, id+".copy", &copy) != nil || copy.ID != id || !workName.MatchString(copy.Name) || !hmac.Equal(copy.MAC, copy.sign(scope)) {
		return unavailable()
	}
	review := &RunReview{Status: "unknown", Copy: "unknown"}
	view.Run = review
	for _, suffix := range []string{".lock", ".broker"} {
		release, err := hostfile.TryLock(filepath.Join(spool, id+suffix))
		if err != nil {
			if hostfile.IsLockBusy(err) {
				review.Status = "busy"
			}
			return unavailable()
		}
		defer release()
	}
	// Reload under both locks so the final authority check cannot be missed.
	if readRunFile(base, id+".copy", &copy) != nil || copy.ID != id || !workName.MatchString(copy.Name) || !hmac.Equal(copy.MAC, copy.sign(scope)) {
		return unavailable()
	}
	review.Denied = copy.Denied
	var result struct {
		ID             string `json:"project_run"`
		Code           *int   `json:"exit_code"`
		Cancelled      bool   `json:"cancelled"`
		Timeout        bool   `json:"timed_out"`
		Error          string `json:"error"`
		ProfilePending bool   `json:"profile_cleanup_failed"`
	}
	if readRunFile(base, filepath.Join(id, "result.json"), &result) == nil && result.ID == id {
		review.ProfilePending = result.ProfilePending
		switch {
		case result.Timeout:
			review.Status = "timeout"
		case result.Cancelled:
			review.Status = "cancelled"
		case result.Error != "":
			review.Status = "failed"
		case result.Code != nil:
			review.Status = "exited"
			review.Exit = result.Code
		}
	}
	if _, e = base.Lstat(copy.Name); errors.Is(e, os.ErrNotExist) {
		review.Copy = "absent"
		return unavailable()
	}
	if !copy.matches(base) {
		return unavailable()
	}
	review.Copy = "present"
	token := sumJSON([]any{"owner-run-copy-v1", owner, copy.MAC, review})
	if confirmation == "" {
		view.Cleanup = &CleanupPreview{Confirmation: token}
		return nil
	}
	if confirmation != token || ctx.Err() != nil || !check() || !copy.matches(base) {
		return tooltask.ErrDenied
	}
	if e = base.RemoveAll(copy.Name); e != nil {
		return tooltask.ErrChanged
	}
	review.Copy = "absent"
	view.Cleanup = &CleanupPreview{Removed: true}
	return nil
}
