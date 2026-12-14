package bot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

// Bind the native projection, including the sender, body, media, mention
// metadata and quote reference. Never persist an extra copy of the content.
func historyHash(m linuxnative.Message) string {
	data, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func (s *runtimeState) historyOrigin(thread, id string, generation int) *inboxItem {
	for i := range s.Inbox {
		item := &s.Inbox[i]
		ev := item.Event.Data
		if ev.MessageID == id && ev.ThreadID == thread && ev.Direction == "incoming" && item.ReceivedRecorded && item.HistoryHash != "" && item.RecallGeneration == generation {
			return item
		}
	}
	return nil
}

func (s *runtimeState) admitsHistory(m linuxnative.Message, generation int) bool {
	if s == nil || s.Server == "" || s.Account == "" || s.Account != m.AccountID || m.ThreadID == "" || m.ID == "" || m.SenderID == "" || m.IsPassiveNotice() {
		return false
	}
	switch m.Direction {
	case "incoming":
		item := s.historyOrigin(m.ThreadID, m.ID, generation)
		return item != nil && item.HistoryHash == historyHash(m)
	case "outgoing":
		// Imported receipt checks, task results and foreign conversations
		// never establish a local text reply. Matching text alone is unsafe.
		if (m.Type != 1 && !m.IsQuotedText()) || m.ServerID == "" || m.Body == "" || m.Link != nil || len(m.Attachments) != 0 {
			return false
		}
		if m.Type == 1 && m.Quote != nil {
			return false
		}
		for _, d := range s.Deliveries {
			if d == nil || d.Thread != m.ThreadID || d.ServerID != m.ServerID {
				continue
			}
			// Input.TraceID is transient. The checkpoint stores the trace on
			// the delivery; loadRuntime restores the in-memory copy.
			if m.IsQuotedText() && (m.Quote == nil || d.Quote == nil || d.Quote.ServerID == "" || d.Quote.ServerID != m.Quote.ServerID) {
				return false
			}
			in := d.Input
			if d.State != "accepted" || d.Bubble < 0 || d.Key == "" || d.Trace == "" || in.TraceID != "" && in.TraceID != d.Trace || in.Account != m.AccountID || in.Thread != m.ThreadID ||
				in.TaskID != "" || in.OriginThread != "" && in.OriginThread != m.ThreadID || in.RequestScopedReply || in.ConversationDelivery || in.SourceOnlyContext || in.RecoveryPrivacy != nil || in.PrivateQuote != "" ||
				d.Text != m.Body || d.SubmittedText != "" && d.SubmittedText != m.Body {
				return false
			}
			if src := in.Source; src != nil && (src.Thread != m.ThreadID || src.Account != m.AccountID || src.MessageID != d.Trace) {
				return false
			}
			item := s.historyOrigin(m.ThreadID, d.Trace, generation)
			return item != nil && !item.RestrictedReply && item.RecoveryPrivacy == nil
		}
	}
	return false
}

func (w *Worker) historyStore() *companion.Store {
	if c, ok := w.model.(*companion.Engine); ok && c.Store != nil {
		return c.Store
	}
	return w.config.HistoryStore
}

func (w *Worker) historyVisible(ctx context.Context, m linuxnative.Message) bool {
	if !w.config.ScopeHistory {
		return true
	}
	if ctx.Err() != nil || !w.allowed[m.ThreadID] || !w.runtime.admitsHistory(m, w.mentionRecallGeneration(m.ThreadID)) {
		return false
	}
	if store := w.historyStore(); store != nil {
		return recallVisible(ctx, store, m)
	}
	return true
}

func recallVisible(ctx context.Context, store *companion.Store, m linuxnative.Message) bool {
	in := NativeMessageInput(m)
	if m.Type == 1 {
		in.OriginalText = &m.Body
	}
	allowed, err := store.NativeRecallAllowed(ctx, in)
	return err == nil && allowed
}

// A console action may run after the worker stops. Check its atomically
// published checkpoint, never a different provider's logs or receipt archive.
func CheckpointHistory(ctx context.Context, dir string, store *companion.Store) func(linuxnative.Message) bool {
	state := readHistoryCheckpoint(ctx, dir)
	return func(m linuxnative.Message) bool {
		return ctx.Err() == nil && store != nil && state.admitsHistory(m, store.NativeRecallGeneration(m.AccountID, m.ThreadID)) && recallVisible(ctx, store, m)
	}
}

// CheckpointAttachment ties the visible native message to this worker's
// original dataset, including the generation at which it was received.
func CheckpointAttachment(ctx context.Context, dir, server string, store *companion.Store, m linuxnative.Message) bool {
	state := readHistoryCheckpoint(ctx, dir)
	return server != "" && state != nil && state.Server == server && m.Direction == "incoming" && store != nil && ctx.Err() == nil &&
		state.admitsHistory(m, store.NativeRecallGeneration(m.AccountID, m.ThreadID)) && recallVisible(ctx, store, m)
}

// MatchesRepairReceipt proves only that the exact incoming native message
// was recorded by this worker. It does not permit delivery or recall. The
// memory transaction must separately verify the reviewed legacy collision.
func MatchesRepairReceipt(ctx context.Context, dir string, store *companion.Store, msg linuxnative.Message) bool {
	if msg.Direction != "incoming" || store == nil {
		return false
	}
	state := readHistoryCheckpoint(ctx, dir)
	return ctx.Err() == nil && state.admitsHistory(msg, store.NativeRecallGeneration(msg.AccountID, msg.ThreadID))
}

func readHistoryCheckpoint(ctx context.Context, dir string) *runtimeState {
	if ctx.Err() != nil {
		return nil
	}
	f, err := os.Open(filepath.Join(dir, "messages-v2.json"))
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxDeliveryCheckpointBytes+1))
	var state runtimeState
	if err != nil || len(data) > MaxDeliveryCheckpointBytes || json.Unmarshal(data, &state) != nil || !SupportedDeliveryCheckpointVersion(state.Version) {
		return nil
	}
	return &state
}
