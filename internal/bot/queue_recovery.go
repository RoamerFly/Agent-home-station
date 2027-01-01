package bot

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// The actor holds worker.lock. The compact stamp is the commit point between
// the compressed recovery image and the existing JSON used by receipt readers.
// Never infer "newest" from modification times or from queue lengths.
type queueStamp struct {
	Current  [32]byte
	Previous [32]byte
}
type queueSnapshot struct {
	digest [32]byte
	files  [3]os.FileInfo
}

func (w *Worker) queuePaths() [3]string {
	p := filepath.Join(w.config.StateDir, "messages-v2.json")
	return [3]string{p, p + ".recovery.gz", p + ".stamp"}
}
func (w *Worker) cacheQueue(hash [32]byte) error {
	s := queueSnapshot{digest: hash}
	for i, p := range w.queuePaths() {
		info, e := os.Stat(p)
		if e != nil {
			return e
		}
		s.files[i] = info
	}
	w.queueSnapshot = s
	return nil
}
func (w *Worker) unchangedQueue() bool {
	for i, p := range w.queuePaths() {
		prev := w.queueSnapshot.files[i]
		info, e := os.Stat(p)
		if e != nil || prev == nil || !os.SameFile(info, prev) || info.Size() != prev.Size() || !info.ModTime().Equal(prev.ModTime()) {
			return false
		}
	}
	return true
}

var errQueueConflict = errors.New("message queue recovery conflict; original files retained")

func validQueueIdentity(b []byte, server, account string) bool {
	var h struct {
		Version         int
		Server, Account string
	}
	return json.Unmarshal(b, &h) == nil && SupportedDeliveryCheckpointVersion(h.Version) && h.Server == server && h.Account == account && server != "" && account != ""
}
func readBoundedQueue(p string, limit int64) ([]byte, error) {
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errQueueConflict
	}
	return b, e
}
func compressQueue(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	z, e := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if e != nil {
		return nil, e
	}
	if _, e = z.Write(b); e != nil {
		return nil, e
	}
	if e = z.Close(); e != nil {
		return nil, e
	}
	return buf.Bytes(), nil
}
func expandQueue(b []byte) ([]byte, error) {
	r, e := gzip.NewReader(bytes.NewReader(b))
	if e != nil {
		return nil, e
	}
	defer r.Close()
	raw, e := io.ReadAll(io.LimitReader(r, MaxDeliveryCheckpointBytes+1))
	if e != nil || len(raw) > MaxDeliveryCheckpointBytes {
		return nil, errQueueConflict
	}
	return raw, nil
}

func (w *Worker) persistQueue() error {
	raw, e := json.Marshal(w.runtime)
	if e != nil {
		return e
	}
	if len(raw) > MaxDeliveryCheckpointBytes {
		return errors.New("durable message queue exceeds limit")
	}
	hash := sha256.Sum256(raw)
	p := w.queuePaths()
	if w.queueSnapshot.files[0] != nil {
		if !w.unchangedQueue() {
			return errQueueConflict
		}
		if hash == w.queueSnapshot.digest {
			return nil
		}
	}
	blob, e := compressQueue(raw)
	if e != nil {
		return e
	}
	if w.queueSnapshot.files[0] == nil && w.queueSnapshot.digest != ([32]byte{}) {
		if e = atomicState(p[2], queueStamp{Current: w.queueSnapshot.digest}); e != nil {
			return e
		}
	}
	if e = atomicQueueBytes(p[1], blob); e != nil {
		return e
	}
	if e = atomicState(p[2], queueStamp{Current: hash, Previous: w.queueSnapshot.digest}); e != nil {
		return e
	}
	if e = atomicQueueBytes(p[0], raw); e != nil {
		return e
	}
	return w.cacheQueue(hash)
}

func (w *Worker) readQueue(server string) ([]byte, error) {
	w.queueSnapshot = queueSnapshot{}
	p := w.queuePaths()
	primary, pe := readBoundedQueue(p[0], MaxDeliveryCheckpointBytes)
	missing := errors.Is(pe, os.ErrNotExist)
	if pe != nil && !missing {
		return nil, pe
	}
	stamp, se := readBoundedQueue(p[2], 1024)
	blob, be := readBoundedQueue(p[1], MaxDeliveryCheckpointBytes)
	if be != nil && !errors.Is(be, os.ErrNotExist) {
		return nil, be
	}
	if errors.Is(se, os.ErrNotExist) {
		// A legacy queue has no stamp. Never bootstrap from an uncommitted
		// recovery image, or from an empty queue after an initialized run.
		if missing {
			if _, e := os.Stat(filepath.Join(w.config.StateDir, "checkpoint.json.queue")); !errors.Is(e, os.ErrNotExist) || be == nil {
				return nil, errQueueConflict
			}
			return nil, pe
		}
		if be == nil {
			return nil, errQueueConflict
		}
		if _, e := os.Stat(filepath.Join(w.config.StateDir, "checkpoint.json.queue")); !errors.Is(e, os.ErrNotExist) {
			return nil, errQueueConflict
		}
		w.queueSnapshot.digest = sha256.Sum256(primary)
		return primary, nil
	}
	var s queueStamp
	if se != nil || json.Unmarshal(stamp, &s) != nil || s.Current == ([32]byte{}) {
		return nil, errQueueConflict
	}
	backup, err := expandQueue(blob)
	backupOK := err == nil && sha256.Sum256(backup) == s.Current
	if missing || sha256.Sum256(primary) != s.Current {
		if !backupOK || !validQueueIdentity(backup, server, w.source.Account()) {
			return nil, errQueueConflict
		}
		if !missing {
			if json.Valid(primary) && (sha256.Sum256(primary) != s.Previous || !validQueueIdentity(primary, server, w.source.Account())) {
				return nil, errQueueConflict
			}
			if e := preserveQueue(p[0], primary); e != nil {
				return nil, e
			}
		}
		if e := atomicQueueBytes(p[0], backup); e != nil {
			return nil, e
		}
		primary = backup
		if w.config.Log != nil {
			w.config.Log("bot_queue_recovered")
		}
	} else if !backupOK {
		if !validQueueIdentity(primary, server, w.source.Account()) {
			return nil, errQueueConflict
		}
		if be == nil {
			if e := preserveQueue(p[1], blob); e != nil {
				return nil, e
			}
		}
		restored, e := compressQueue(primary)
		if e != nil {
			return nil, e
		}
		if e = atomicQueueBytes(p[1], restored); e != nil {
			return nil, e
		}
	}
	return primary, w.cacheQueue(s.Current)
}
func preserveQueue(p string, b []byte) error {
	return atomicQueueBytes(fmt.Sprintf("%s.damaged-%x", p, sha256.Sum256(b)), b)
}

func (s runtimeState) preStartQueue() bool {
	if !SupportedDeliveryCheckpointVersion(s.Version) || len(s.Inbox)+len(s.Deliveries)+len(s.Plans)+len(s.MediaReplies)+len(s.Wakes)+len(s.Recalls)+len(s.ClosedRounds)+len(s.SendGates) > 0 {
		return false
	}
	if len(s.Media) == 0 && len(s.ReceiptChecks) == 0 {
		return false
	}
	for _, r := range s.ReceiptChecks {
		if r.Key == "" || r.Thread == "" || r.Trace == "" || (r.State != "waiting" && r.State != "awaiting_evidence") {
			return false
		}
	}
	return true
}

// SyncStatus distinguishes actively checked sends from evidence held for
// review. A media review is not necessarily an unconfirmed text receipt.
type SyncStatus struct {
	Cursor     string `json:"event_cursor,omitempty"`
	Inbox      int    `json:"inbox"`
	Checking   int    `json:"checking_receipts"`
	HeldText   int    `json:"held_text"`
	HeldMedia  int    `json:"held_media"`
	QueueBytes int64  `json:"queue_bytes"`
	QueueLimit int64  `json:"queue_limit"`
}

func (w *Worker) syncStatus(cursor string) SyncStatus {
	s := SyncStatus{Cursor: cursor, Inbox: len(w.runtime.Inbox), QueueLimit: MaxDeliveryCheckpointBytes}
	if f := w.queueSnapshot.files[0]; f != nil {
		s.QueueBytes = f.Size()
	}
	for _, r := range w.runtime.ReceiptChecks {
		if r.State == "waiting" && !r.Manual && !r.Paused {
			s.Checking++
		} else if r.State == "awaiting_evidence" || r.State == "waiting" {
			if r.Kind == "" || r.Kind == "text" {
				s.HeldText++
			} else {
				s.HeldMedia++
			}
		}
	}
	for _, d := range w.runtime.Deliveries {
		switch d.State {
		case "awaiting_evidence":
			s.HeldText++
		case "submitting", "waiting", "cancelled_reconciling":
			s.Checking++
		}
	}
	for _, d := range w.runtime.Media {
		if d.State == "needs_review" {
			s.HeldMedia++
		} else if awaitingMediaReceipt(d) {
			s.Checking++
		}
	}
	return s
}
