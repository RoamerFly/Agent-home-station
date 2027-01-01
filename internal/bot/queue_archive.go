package bot

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// An archive is evidence only. It must never become a live send queue.
// Address it by the uncompressed content so a repeated attempt is idempotent.
func (w *Worker) archiveQueue() error {
	raw, e := json.Marshal(w.runtime)
	if e != nil {
		return e
	}
	if len(raw) > MaxDeliveryCheckpointBytes {
		return errors.New("queue too large to archive safely")
	}
	hash := sha256.Sum256(raw)
	dir := filepath.Join(w.config.StateDir, "queue-archive")
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	p := filepath.Join(dir, fmt.Sprintf("%x.json.gz", hash))
	if _, e = os.Stat(p); errors.Is(e, os.ErrNotExist) {
		compressed, e := compressQueue(raw)
		if e != nil {
			return e
		}
		if e = atomicQueueBytes(p, compressed); e != nil {
			return e
		}
	} else if e != nil {
		return e
	}
	blob, e := readBoundedQueue(p, MaxDeliveryCheckpointBytes)
	if e != nil {
		return e
	}
	readBack, e := expandQueue(blob)
	if e != nil || sha256.Sum256(readBack) != hash {
		return errors.New("queue archive verification failed")
	}
	return nil
}

func (w *Worker) protectedTraces() map[string]bool {
	protected := map[string]bool{}
	for _, it := range w.runtime.Inbox {
		if inboxActivePhase(it.Phase) || it.Phase == "failed" && it.Backlog && !it.BacklogRecoveryAttempted {
			protected[it.Event.Data.MessageID] = true
			protected[it.FollowupParent] = true
			protected[it.BacklogParent] = true
		}
	}
	for _, d := range w.runtime.Deliveries {
		if d.State != "accepted" && d.State != "stopped" {
			protected[d.Trace] = true
		}
	}
	for _, p := range w.runtime.Plans {
		if !p.terminal() || p.WakePending || len(p.PendingRecall) > 0 || p.StopReason == "correction_receipt_awaiting_evidence" || p.StopReason == "reply_evidence_epoch_changed" {
			protected[p.Input.TraceID] = true
		}
	}
	for _, m := range w.runtime.Media {
		if !m.terminal() || m.State == "needs_review" || m.Paused || m.UserCancelled || m.CrossRequester != "" && !m.CrossSettled {
			protected[m.Trace] = true
		}
	}
	for _, r := range w.runtime.MediaReplies {
		if !r.terminal() {
			protected[r.Trace] = true
		}
	}
	for _, r := range w.runtime.ReceiptChecks {
		if r.State == "waiting" || r.State == "awaiting_evidence" {
			protected[r.Trace] = true
		}
	}
	for _, r := range w.runtime.Wakes {
		if r.State == "waiting" || r.State == "claimed" || r.State == "running" {
			protected[r.Parent] = true
		}
	}
	return protected
}

// Only run at an inbox boundary. A send can hold a pointer into Inbox.
func (w *Worker) pruneInbox() error {
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	protected := w.protectedTraces()
	keep := make([]inboxItem, 0, len(w.runtime.Inbox))
	for i, item := range w.runtime.Inbox {
		if protected[item.Event.Data.MessageID] || !item.Updated.Before(cutoff) && (len(w.runtime.Inbox) < 4000 || i >= len(w.runtime.Inbox)-3000) {
			keep = append(keep, item)
		}
	}
	if len(keep) == len(w.runtime.Inbox) {
		return nil
	}
	if e := w.archiveQueue(); e != nil {
		return e
	}
	w.runtime.Inbox = keep
	return nil
}
func (w *Worker) pruneDeliveries() error {
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	protected := w.protectedTraces()
	keep := make([]*delivery, 0, len(w.runtime.Deliveries))
	for _, d := range w.runtime.Deliveries {
		if protected[d.Trace] || d.Created.After(cutoff) {
			keep = append(keep, d)
		}
	}
	if len(keep) == len(w.runtime.Deliveries) {
		return nil
	}
	if e := w.archiveQueue(); e != nil {
		return e
	}
	w.runtime.Deliveries = keep
	return nil
}
