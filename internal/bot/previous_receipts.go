package bot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
	"wechat-bot/internal/linuxnative"
)

// A source change must leave the old context behind. This projection has
// neither content nor a submit path. It can only look up an existing key.
type receiptCheck struct {
	Manual     bool      `json:"manual,omitempty"` // dormant across source changes, never polled
	Paused     bool      `json:"paused,omitempty"`
	Kind       string    `json:"kind,omitempty"` // absent on 0.2.4-0.2.7 text checks
	SourceHash string    `json:"source_hash,omitempty"`
	Parts      int       `json:"parts,omitempty"`
	FirstPart  int       `json:"first_part,omitempty"`
	PartIDs    []string  `json:"part_ids,omitempty"`
	Cancelled  bool      `json:"cancel_requested,omitempty"`
	Multiple   bool      `json:"multiple,omitempty"`
	Key        string    `json:"key"`
	Thread     string    `json:"thread"`
	Trace      string    `json:"trace"`
	ID         string    `json:"id,omitempty"`
	State      string    `json:"state"`
	ServerID   string    `json:"server_id,omitempty"`
	Next       time.Time `json:"next"`
	Checks     int       `json:"checks,omitempty"`
}

// CarryReceiptChecks runs after stopping the account's worker and before
// publishing the new source. Do not copy the cursor: fresh work starts at tail.
func CarryReceiptChecks(oldDir, newDir, account string) error {
	f, err := os.Open(filepath.Join(oldDir, "messages-v2.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxDeliveryCheckpointBytes+1))
	if err != nil {
		return err
	}
	var old runtimeState
	invalid := errors.New("invalid receipt checkpoint")
	if len(data) > MaxDeliveryCheckpointBytes || json.Unmarshal(data, &old) != nil || account == "" || old.Account != account || old.Server == "" || !SupportedDeliveryCheckpointVersion(old.Version) {
		return invalid
	}
	next := runtimeState{Version: 1, Server: old.Server, Account: account}
	seen := make(map[string]bool)
	add := func(r receiptCheck) error {
		if r.Key == "" || r.Thread == "" || r.Trace == "" || seen[r.Key] {
			return invalid
		}
		seen[r.Key] = true
		next.ReceiptChecks = append(next.ReceiptChecks, r)
		return nil
	}
	for _, r := range old.ReceiptChecks {
		if r.State == "waiting" || r.State == "awaiting_evidence" {
			r.Manual = r.Manual || r.State == "awaiting_evidence"
			if err := add(r); err != nil {
				return err
			}
		}
	}
	for _, d := range old.Deliveries {
		if d == nil {
			return invalid
		}
		if d.State == "accepted" || d.State == "stopped" || d.Bubble < 0 {
			continue
		}
		if len(d.PreviousKeys) == 0 && d.SubmittedText == "" && d.ID == "" {
			continue
		}
		if d.Input.Account != account || d.Input.Thread != d.Thread {
			return invalid
		}
		r := receiptCheck{Thread: d.Thread, Trace: d.Trace, State: "waiting", Next: d.Next, Checks: d.UncertainRounds, Cancelled: d.Cancelled, Multiple: len(d.PreviousKeys) > 0}
		if d.State == "awaiting_evidence" {
			r.Manual, r.State = true, "awaiting_evidence"
		}
		// A crash can leave the replacement prepared but not submitted.
		// Each earlier key still names a separate native attempt.
		for _, key := range d.PreviousKeys {
			r.Key = key
			if err := add(r); err != nil {
				return err
			}
		}
		if d.SubmittedText == "" && d.ID == "" {
			continue
		}
		r.Key, r.ID = d.Key, d.ID
		if err := add(r); err != nil {
			return err
		}
	}
	for _, d := range old.Media {
		if d == nil {
			return invalid
		}
		if d.terminal() && d.State != "needs_review" || d.CrossRequester != "" || d.CrossTask != "" {
			continue
		}
		// A key is allocated on preparation, before a native request exists.
		if d.ID == "" && d.State != "submitting" && d.State != "checking_receipt" && d.State != "cancelling" {
			continue
		}
		if d.Input.Account != account || d.Status.ThreadID != "" && d.Status.ThreadID != d.Input.Thread ||
			d.Status.ID != "" && d.Status.ID != d.ID || d.Status.SourceID != "" && d.Status.SourceID != d.SourceID {
			return invalid
		}
		if !receiptMediaKind(d.Kind) {
			continue
		}
		r := receiptCheck{Kind: d.Kind, Key: d.Key, ID: d.ID, SourceHash: messageHash(d.SourceID), Thread: d.Input.Thread,
			Trace: d.Trace, State: "waiting", Next: d.Next, Cancelled: d.UserCancelled || d.Status.CancelRequested}
		if d.SourceID == "" {
			r.SourceHash = ""
		}
		if d.Paused || d.State == "needs_review" || r.SourceHash == "" {
			r.Manual, r.Paused, r.State = true, d.Paused, "awaiting_evidence"
		}
		if d.Kind == "voice" {
			r.Parts = len(d.Status.VoiceChunks)
		}
		if err := add(r); err != nil {
			return err
		}
	}
	if len(next.ReceiptChecks) == 0 {
		return nil
	}
	if err = os.Mkdir(newDir, 0700); err != nil {
		return err
	}
	return atomicState(filepath.Join(newDir, "messages-v2.json"), next)
}

// Deliberately excludes submit, retry and cancel.
type receiptReader interface {
	LookupSend(context.Context, string) (linuxnative.ToolStatus, error)
	ToolSendStatus(context.Context, string) (linuxnative.ToolStatus, error)
}

func receiptMediaKind(kind string) bool {
	switch kind {
	case "image", "video", "file", "voice":
		return true
	}
	return false
}

func (r receiptCheck) kind() string {
	if r.Kind == "" {
		return "text"
	}
	return r.Kind
}

func (r receiptCheck) lookup(ctx context.Context, reader receiptReader, account string) (linuxnative.ToolStatus, bool) {
	var s linuxnative.ToolStatus
	err := linuxnative.ErrToolNotFound
	if r.ID != "" && receiptMediaKind(r.Kind) {
		s, err = reader.ToolSendStatus(ctx, r.ID)
	}
	if errors.Is(err, linuxnative.ErrToolNotFound) && r.Key != "" && ctx.Err() == nil {
		s, err = reader.LookupSend(ctx, r.Key)
	}
	if err != nil || s.AccountID != account || s.ThreadID != r.Thread || s.ID == "" || r.ID != "" && s.ID != r.ID {
		return s, false
	}
	if r.kind() == "text" {
		return s, s.Kind == "text"
	}
	// Native media jobs may use the generic "send" kind. Bind them
	// to the original source without passing a reusable source handle.
	if !receiptMediaKind(r.Kind) || s.Kind != r.Kind && s.Kind != "send" || s.SourceID == "" || messageHash(s.SourceID) != r.SourceHash {
		return s, false
	}
	if r.Kind == "voice" {
		s = s.WithVoiceReceipts()
	}
	return s, true
}

func (w *Worker) checkPreviousReceipts(ctx context.Context) {
	reader, ok := w.sender.(receiptReader)
	if !ok || w.runtime == nil || len(w.runtime.ReceiptChecks) == 0 || w.draining() {
		return
	}
	for i := range w.runtime.ReceiptChecks {
		r := &w.runtime.ReceiptChecks[i]
		if r.Manual || r.State != "waiting" || time.Now().Before(r.Next) || ctx.Err() != nil {
			continue
		}
		if !w.allowed[r.Thread] {
			continue
		}
		read, cancel := context.WithTimeout(ctx, 5*time.Second)
		if auth := w.config.AuthorizeThread; auth != nil {
			allowed, err := auth(read, r.Thread)
			if err != nil || !allowed {
				cancel()
				r.Next = time.Now().Add(time.Minute)
				continue
			}
		}
		status, matched := r.lookup(read, reader, w.runtime.Account)
		cancel()
		if ctx.Err() != nil {
			return
		}
		record := Record{ReceiptRef: messageHash(r.Key), ThreadID: r.Thread, MessageID: r.Trace, Origin: "bot", Reason: "delivery_confirmed_by_receipt_or_sync"}
		if matched {
			r.ID = status.ID
			if r.Kind == "voice" {
				r.Parts = max(r.Parts, len(status.VoiceChunks))
			}
		}
		switch {
		case matched && mediaStatusConfirmed(status, r.kind()) && len(status.VoiceChunks) >= r.Parts:
			r.State, r.ID, r.ServerID = "accepted", status.ID, status.ServerID
			record.Event, record.Category, record.Status, record.SendID = "message_sent", "sent", "accepted", r.ID
			if r.Kind == "voice" {
				r.FirstPart = status.VoiceChunks[0].Index
				r.PartIDs = make([]string, len(status.VoiceChunks))
				for i, part := range status.VoiceChunks {
					r.PartIDs[i] = part.ServerID
				}
				record.Reason = "previous_voice_receipt_confirmed"
			} else if receiptMediaKind(r.Kind) {
				record.Reason = "previous_media_receipt_confirmed"
			}
		case matched && (status.State == "failed" || status.State == "cancelled"):
			r.State, r.ID = status.State, status.ID
			record.Event, record.Category, record.Status, record.SendID, record.Reason = "send_failed", "error", r.State, r.ID, "previous_source_delivery_failed"
			if r.Multiple {
				record.Event, record.Category, record.Reason = "delivery_attempt_ended", "decision", "previous_attempt_ended"
			}
		default:
			r.Checks++
			if r.Checks >= 6 {
				r.State = "awaiting_evidence"
				record.Event, record.Category, record.Status, record.Reason = "delivery_receipt_paused", "decision", "waiting", "delivery_receipt_awaiting_evidence"
			} else {
				r.Next = time.Now().Add(deliveryBackoff(w.config.Options.RetryDelaySeconds, r.Checks))
			}
		}
		w.persistErr = w.saveRuntime()
		// A prior source's receipt is evidence only. Do not mark a new inbox
		// item as replied, observe its mentions, or wake any conversation plan.
		if w.persistErr == nil && record.Event != "" && w.config.Record != nil {
			w.config.Record(record)
		}
		// Leave room for incoming messages between lookups.
		return
	}
}
