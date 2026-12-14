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
type textReceiptCheck struct {
	Key      string    `json:"key"`
	Thread   string    `json:"thread"`
	Trace    string    `json:"trace"`
	ID       string    `json:"id,omitempty"`
	State    string    `json:"state"`
	ServerID string    `json:"server_id,omitempty"`
	Next     time.Time `json:"next"`
	Checks   int       `json:"checks,omitempty"`
}

// CarryTextReceiptChecks runs after stopping the account's worker and before
// publishing the new source. Do not copy the cursor: fresh work starts at tail.
func CarryTextReceiptChecks(oldDir, newDir, account string) error {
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
	add := func(r textReceiptCheck) error {
		if r.Key == "" || r.Thread == "" || r.Trace == "" || seen[r.Key] {
			return invalid
		}
		seen[r.Key] = true
		next.ReceiptChecks = append(next.ReceiptChecks, r)
		return nil
	}
	for _, r := range old.ReceiptChecks {
		if r.State == "waiting" {
			if err := add(r); err != nil {
				return err
			}
		}
	}
	for _, d := range old.Deliveries {
		if d == nil {
			return invalid
		}
		if d.State == "accepted" || d.State == "stopped" || d.State == "awaiting_evidence" || d.Bubble < 0 || d.SubmittedText == "" && d.ID == "" {
			continue
		}
		if d.Input.Account != account || d.Input.Thread != d.Thread {
			return invalid
		}
		if err := add(textReceiptCheck{Key: d.Key, Thread: d.Thread, Trace: d.Trace, ID: d.ID, State: "waiting", Next: d.Next, Checks: d.UncertainRounds}); err != nil {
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

type textReceiptReader interface {
	LookupSend(context.Context, string) (linuxnative.ToolStatus, error)
}

func (w *Worker) checkPreviousReceipts(ctx context.Context) {
	reader, ok := w.sender.(textReceiptReader)
	if !ok || w.runtime == nil || len(w.runtime.ReceiptChecks) == 0 || w.draining() {
		return
	}
	for i := range w.runtime.ReceiptChecks {
		r := &w.runtime.ReceiptChecks[i]
		if r.State != "waiting" || time.Now().Before(r.Next) || ctx.Err() != nil {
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
		status, err := reader.LookupSend(read, r.Key)
		cancel()
		if ctx.Err() != nil {
			return
		}
		record := Record{ThreadID: r.Thread, MessageID: r.Trace, Origin: "bot", Reason: "delivery_confirmed_by_receipt_or_sync"}
		matched := err == nil && status.AccountID == w.runtime.Account && status.ThreadID == r.Thread && status.Kind == "text" && status.ID != "" && (r.ID == "" || status.ID == r.ID)
		switch {
		case matched && status.State == "accepted" && status.ServerID != "":
			r.State, r.ID, r.ServerID = "accepted", status.ID, status.ServerID
			record.Event, record.Category, record.Status, record.SendID = "message_sent", "sent", "accepted", r.ID
		case matched && (status.State == "failed" || status.State == "cancelled"):
			r.State, r.ID = status.State, status.ID
			record.Event, record.Category, record.Status, record.SendID, record.Reason = "send_failed", "error", r.State, r.ID, "previous_source_delivery_failed"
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
