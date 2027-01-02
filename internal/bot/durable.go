package bot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

type inboxItem struct {
	RestrictedReply          bool                              `json:"restricted_reply,omitempty"`
	HistoryHash              string                            `json:"history_hash,omitempty"`
	RecallGeneration         int                               `json:"recall_generation,omitempty"`
	ReceivedAt               time.Time                         `json:"received_at,omitzero"`
	Mention                  *mentionReceipt                   `json:"mention,omitempty"`
	Backlog                  bool                              `json:"backlog,omitempty"`
	BacklogParent            string                            `json:"backlog_parent,omitempty"`
	GroupDeferred            bool                              `json:"group_deferred,omitempty"`
	BacklogRecoveryAttempted bool                              `json:"backlog_recovery_attempted,omitempty"`
	FollowupParent           string                            `json:"followup_parent,omitempty"`
	FollowupConsumed         bool                              `json:"followup_consumed,omitempty"`
	OwnerModelReview         bool                              `json:"owner_model_review,omitempty"`
	ReceivedRecorded         bool                              `json:"received_recorded,omitempty"`
	AggregateUntil           time.Time                         `json:"aggregate_until,omitempty"`
	CollectedAt              time.Time                         `json:"collected_at,omitempty"`
	ToolStarted              bool                              `json:"tool_started,omitempty"`
	EvidenceResumeAttempted  bool                              `json:"evidence_resume_attempted,omitempty"`
	Event                    linuxnative.Event                 `json:"event"`
	Phase                    string                            `json:"phase"`
	Updated                  time.Time                         `json:"updated"`
	RetryAfter               time.Time                         `json:"retry_after,omitempty"`
	ToolRetryAttempts        int                               `json:"tool_retry_attempts,omitempty"`
	ToolRetryReason          string                            `json:"tool_retry_reason,omitempty"`
	RecoveryTools            []companion.RecoveryToolResult    `json:"recovery_tools,omitempty"`
	RecoveryEvidence         *companion.GenerationEvidence     `json:"recovery_evidence,omitempty"`
	RecoveryPrivacy          *companion.RecoveryPrivacyBinding `json:"recovery_privacy,omitempty"`
	ReplayNonce              string                            `json:"replay_nonce,omitempty"`
}

func (w *Worker) ownerModelReview(id string) bool {
	if w.runtime != nil {
		for _, item := range w.runtime.Inbox {
			if item.Event.Data.MessageID == id {
				return item.OwnerModelReview
			}
		}
	}
	return false
}

type runtimeState struct {
	ReceiptChecks []receiptCheck       `json:"receipt_checks,omitempty"`
	SendGates     map[string]time.Time `json:"send_gates,omitempty"`
	ClosedRounds  map[string]bool      `json:"closed_rounds,omitempty"`
	Recalls       []*recallIntent      `json:"recalls,omitempty"`
	Wakes         []*conversationWake  `json:"conversation_wakes,omitempty"`
	Plans         []*utterancePlan     `json:"utterance_plans,omitempty"`
	Version       int                  `json:"version"`
	Server        string               `json:"server"`
	Account       string               `json:"account"`
	Inbox         []inboxItem          `json:"inbox"`
	Deliveries    []*delivery          `json:"deliveries"`
	Media         []*mediaDelivery     `json:"media,omitempty"`
	MediaReplies  []*mediaReply        `json:"media_replies,omitempty"`
}

func atomicState(path string, value any) error {
	b, e := json.Marshal(value)
	if e != nil {
		return e
	}
	return atomicQueueBytes(path, b)
}

func atomicQueueBytes(path string, b []byte) error {
	if len(b) > MaxDeliveryCheckpointBytes {
		return errors.New("durable message queue exceeds limit")
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".queue-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if e = replaceQueueCheckpoint(f.Name(), path); e != nil {
		return e
	}
	return syncDirectory(filepath.Dir(path))
}
func (w *Worker) reportSync(cursor string) {
	if w.config.SyncProgress != nil && w.runtime != nil {
		w.config.SyncProgress(w.syncStatus(cursor))
	}
}
func (w *Worker) saveRuntime() error {
	if w.runtime == nil {
		return nil
	}
	return w.persistQueue()
}
func (w *Worker) queuePhase(id, phase string) {
	if w.runtime == nil || id == "" {
		return
	}
	for i := range w.runtime.Inbox {
		item := &w.runtime.Inbox[i]
		if item.Event.Data.MessageID == id {
			if w.roundClosed(item.Event.Data.ThreadID, id) && phase != "completed" {
				return
			}
			if item.Phase == phase && (phase == "sending" || phase == "replied" || phase == "needs_review" || phase == "stopped") {
				return
			}
			if phase == "tool_running" {
				item.ToolStarted = true
			}
			item.Phase = phase
			for j := range w.runtime.Inbox {
				child := &w.runtime.Inbox[j]
				if child.BacklogParent == id && child.Event.Data.MessageID != id {
					if phase == "model_running" || phase == "tool_running" || phase == "processing" {
						child.Phase = "backlog_grouped"
					} else {
						child.Phase = phase
					}
					child.Updated = time.Now().UTC()
				}
			}
			item.Updated = time.Now().UTC()
			if phase == "read_pending" {
				item.RetryAfter = time.Now().Add(30 * time.Second)
			}
			w.persistErr = w.saveRuntime()
			return
		}
	}
}
func (w *Worker) loadRuntime(server string) error {
	s := runtimeState{Version: 1, Server: server, Account: w.source.Account(), Inbox: []inboxItem{}, Deliveries: []*delivery{}}
	b, e := w.readQueue(server)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if e == nil && (len(b) > MaxDeliveryCheckpointBytes || !validQueueIdentity(b, server, w.source.Account()) || json.Unmarshal(b, &s) != nil || !SupportedDeliveryCheckpointVersion(s.Version) || s.Server != server || s.Account != w.source.Account()) {
		return errors.New("persistent queue corrupt or account mismatch")
	}
	if len(s.Inbox) > 5000 || len(s.Deliveries) > 3000 || len(s.Media) > 1000 || len(s.MediaReplies) > 1000 {
		return errors.New("persistent queue exceeds bound")
	}
	// A verified checkpoint starts a new recovery attempt. A prior host
	// acknowledgment error does not describe this loaded queue.
	w.persistErr = nil
	w.runtime = &s
	// Preserve autonomous-surf provenance across legacy wake chains on restart.
	for _, p := range s.Plans {
		if p != nil && w.surfOrigin(p.Input) {
			p.Input.Surf = true
		}
	}
	for _, d := range s.Media {
		if d != nil && w.surfOrigin(d.Input) {
			d.Input.Surf = true
		}
	}
	for _, r := range s.MediaReplies {
		if r != nil && w.surfOrigin(r.Input) {
			r.Input.Surf = true
		}
	}
	for _, d := range s.Deliveries {
		if d != nil && w.surfOrigin(d.Input) {
			d.Input.Surf = true
		}
	}
	for _, media := range s.Media {
		if media == nil {
			return errors.New("persistent media invalid")
		}
		media.Input.TraceID = media.Trace
		if media.ResumeOriginID != "" {
			s.Version = 2
		}
		restoreOriginInputTrace(media.OriginInput)
		if media.State != "checking_receipt" && awaitingMediaReceipt(media) && media.ReconcileAfter.IsZero() && media.Next.After(time.Now()) {
			// Legacy queues used one deadline for both reads and writes. Keep
			// their retry backoff, but discover late receipts immediately.
			media.ReconcileAfter, media.Next = media.Next, time.Now()
		}
		if !media.UserCancelled && !media.Paused && media.State == "needs_review" && (media.ID != "" || media.Key != "") &&
			(media.Reason == "media_receipt_unverified_native_retry_denied" || media.Reason == "media_status_unavailable_after_deadline") {
			media.State, media.Reason = "checking_receipt", "media_readonly_receipt_pending"
			media.Next = time.Now()
		}
	}
	for _, d := range s.Deliveries {
		if d == nil {
			return errors.New("persistent delivery invalid")
		}
		d.Input.TraceID = d.Trace
	}
	if len(s.Wakes) > 200 {
		return errors.New("conversation wakes exceed bound")
	}
	for _, wake := range s.Wakes {
		if wake == nil || wake.Input.Thread == "" || wake.Parent == "" {
			return errors.New("conversation wake invalid")
		}
		if wake.State == "claimed" || wake.State == "running" {
			wake.State = "interrupted"
		}
	}
	if len(s.Plans) > 1000 {
		return errors.New("persistent utterance plans exceed bound")
	}
	for _, p := range s.Plans {
		if p != nil {
			p.Input.TraceID = p.Trace
			p.Input.PersonaOverride = w.config.GroupRules[p.Input.Thread].Persona
			p.InboxChecked = false
			if p.Quote != nil {
				p.Input.QuoteServerID = p.Quote.ServerID
			}
			// Older queues recorded every new message as an interruption. Retain
			// only the original requester's explicit self-corrections before any
			// persisted review can run after an upgrade.
			if p.ReviewReason == "new_message" {
				p.retainExplicitCorrections()
				if p.State == "review_pending" && len(p.Updates) == 0 {
					// Index is authoritative if a legacy return state is malformed.
					if p.Index == len(p.Messages) {
						p.State = "accepted"
					} else {
						p.State = "queued"
					}
					p.ReviewReason, p.ReviewReturnState = "", ""
				}
			}
		}
		if p == nil || len(p.Messages) < 1 || p.Index < 0 || p.Index > len(p.Messages) || p.Index == len(p.Messages) && !p.terminal() && !(p.State == "review_pending" && p.ReviewReason == "new_message" && p.ReviewReturnState == "accepted") || p.Input.Thread == "" || p.Slot < 0 {
			return errors.New("persistent utterance plan invalid; retained")
		}
	}
	for _, r := range s.MediaReplies {
		if r == nil || len(r.Messages) < 1 || r.Expected < 1 || r.Index < 0 || r.Index > len(r.Messages) || r.Index == len(r.Messages) && !r.terminal() {
			return errors.New("persistent media reply invalid; not discarded")
		}
	}
	changed := false
	legacyTasks := map[string]companion.Input{}
	for _, closed := range w.config.ClosedRounds {
		if closed.Thread == "" || closed.Trace == "" {
			continue
		}
		found, tasks := w.stopRoundQueues(closed.Thread, closed.Trace)
		for id, in := range tasks {
			legacyTasks[id] = in
		}
		if w.roundClosed(closed.Thread, closed.Trace) && !found {
			continue
		}
		if s.ClosedRounds == nil {
			s.ClosedRounds = map[string]bool{}
		}
		s.ClosedRounds[roundKey(closed.Thread, closed.Trace)] = true
		changed = true
	}
	if w.recoverSafeFailedBacklogs() {
		changed = true
	}
	if changed {
		if err := w.saveRuntime(); err != nil {
			return err
		}
	}
	for _, in := range legacyTasks {
		w.finishAgentTask(in, "manual_completion")
	}
	return w.persistErr
}

// A failed offline model turn with no tool or delivery effects can be resumed
// once after an upgrade/restart. Persist the attempt before generation starts,
// so a repeatedly failing provider cannot create a restart loop.
func (w *Worker) recoverSafeFailedBacklogs() bool {
	if w.runtime == nil || w.config.Options == nil || !w.config.Options.RecoverBacklog {
		return false
	}
	groups := map[string][]int{}
	for i, item := range w.runtime.Inbox {
		if item.Backlog && item.BacklogParent != "" && item.Phase == "failed" && !item.BacklogRecoveryAttempted && !item.Updated.IsZero() && time.Since(item.Updated) >= 0 && time.Since(item.Updated) <= 12*time.Hour {
			key := roundKey(item.Event.Data.ThreadID, item.BacklogParent)
			groups[key] = append(groups[key], i)
		}
	}
	changed := false
	for _, indices := range groups {
		anchor := w.runtime.Inbox[indices[0]].BacklogParent
		thread := w.runtime.Inbox[indices[0]].Event.Data.ThreadID
		if w.roundClosed(thread, anchor) {
			continue
		}
		anchorFound, safe := false, true
		for _, item := range w.runtime.Inbox {
			if item.Event.Data.ThreadID == thread && item.BacklogParent == anchor && (item.Phase != "failed" || item.BacklogRecoveryAttempted) {
				safe = false
				break
			}
		}
		for _, index := range indices {
			item := &w.runtime.Inbox[index]
			anchorFound = anchorFound || item.Event.Data.MessageID == anchor
			if item.ToolStarted || replayHasEffects(w.runtime, item.Event.Data.MessageID) || w.roundClosed(thread, item.Event.Data.MessageID) {
				safe = false
				break
			}
		}
		if !anchorFound || !safe {
			continue
		}
		for _, index := range indices {
			item := &w.runtime.Inbox[index]
			item.Phase, item.BacklogParent = "received", ""
			item.BacklogRecoveryAttempted = true
			item.RetryAfter = time.Time{}
			item.Updated = time.Now().UTC()
		}
		changed = true
	}
	return changed
}

// Fix a group turn's deadline when its first receipt arrives. Later receipts
// share it; a steady conversation cannot postpone the decision indefinitely.
func (w *Worker) collectionDeadline(thread string, at time.Time, window time.Duration) time.Time {
	if window <= 0 {
		return time.Time{}
	}
	if strings.HasSuffix(thread, "@chatroom") {
		for i := len(w.runtime.Inbox) - 1; i >= 0; i-- {
			prior := w.runtime.Inbox[i]
			if prior.Event.Data.ThreadID != thread || prior.AggregateUntil.IsZero() {
				continue
			}
			if prior.Phase == "received" && at.Before(prior.AggregateUntil) {
				return prior.AggregateUntil
			}
			break
		}
	}
	return at.Add(window)
}

// A live conversation has no collection deadline. Keep its incoming queue
// records on the active round even before those messages are read.
func (w *Worker) pendingQueueParent(thread string) string {
	if w.generation != nil {
		if job := w.generation.jobs[thread]; job != nil {
			return job.input.TraceID
		}
	}
	for _, plan := range w.runtime.Plans {
		if plan.Input.Thread != thread || plan.terminal() || plan.MediaCaption && w.mediaTraceOnlyUnknown(plan.Input.TraceID) {
			continue
		}
		if d := w.planDelivery(plan); d != nil && (d.State == "waiting" && d.UncertainRounds > 0 || d.State == "awaiting_evidence") {
			continue
		}
		return plan.Input.TraceID
	}
	for _, media := range w.runtime.Media {
		if media.Input.Thread == thread && !media.terminal() && !awaitingMediaReceipt(media) {
			if media.Trace != "" {
				return media.Trace
			}
			if media.Input.TraceID != "" {
				return media.Input.TraceID
			}
		}
	}
	for _, reply := range w.runtime.MediaReplies {
		if reply.Input.Thread == thread && !reply.terminal() && !w.mediaTraceOnlyUnknown(reply.Trace) {
			if reply.Trace != "" {
				return reply.Trace
			}
			if reply.Input.TraceID != "" {
				return reply.Input.TraceID
			}
		}
	}
	return ""
}

func (w *Worker) drainInbox(ctx context.Context) error {
	if err := w.prepareMentionReceipts(ctx); err != nil {
		return err
	}
	for i := range w.runtime.Inbox {
		if w.draining() {
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		item := &w.runtime.Inbox[i]
		if w.roundClosed(item.Event.Data.ThreadID, item.Event.Data.MessageID) || item.BacklogParent != "" && w.roundClosed(item.Event.Data.ThreadID, item.BacklogParent) {
			continue
		}
		if item.Mention != nil && item.Mention.Kind == mentionReview && item.Phase == "received" && w.pendingConversationThread(item.Event.Data.ThreadID) {
			continue
		}
		if !w.mentionRoom(item.Event.Data.ThreadID) && item.GroupDeferred && item.Phase == "received" {
			if w.pendingConversationThread(item.Event.Data.ThreadID) {
				continue
			}
			ids := map[string]bool{}
			for j := range w.runtime.Inbox {
				peer := &w.runtime.Inbox[j]
				if peer.GroupDeferred && peer.Phase == "received" && peer.Event.Data.ThreadID == item.Event.Data.ThreadID && peer.AggregateUntil.Equal(item.AggregateUntil) {
					ids[peer.Event.Data.MessageID] = true
				}
			}
			if err := w.processConversationBatch(ctx, item.Event.Data.ThreadID, ids); err != nil {
				return err
			}
			continue
		}
		if item.Backlog && !w.mentionRoom(item.Event.Data.ThreadID) && !item.OwnerModelReview && (item.Phase == "received" || item.Phase == "read_pending" || item.Phase == "backlog_grouped") {
			if err := w.processUnreadConversation(ctx, item.Event.Data.ThreadID); err != nil {
				return err
			}
			continue
		}
		if time.Now().Before(item.RetryAfter) {
			continue
		}
		if time.Now().Before(item.AggregateUntil) {
			continue
		}
		if item.Phase == "waiting_tool_retry" {
			item.Phase = "retrying_tool"
			w.activity(Record{Event: "tool_retry_started", Category: "tool", ThreadID: item.Event.Data.ThreadID, MessageID: item.Event.Data.MessageID, Tool: "share-reader", ToolStage: "observation", Status: "retrying_tool", Reason: item.ToolRetryReason, RetryAttempts: item.ToolRetryAttempts, Origin: "wechat"})
			if err := w.saveRuntime(); err != nil {
				return err
			}
		}
		switch item.Phase {
		case "received", "processing", "read_pending", "retrying_model", "retrying_tool":
		default:
			continue
		}
		// Group messages already collected during the same short window share
		// one decision. Keep explicit reviews, active tasks and delayed retries
		// on their own lifecycle, including their cancellation fast path.
		thread := item.Event.Data.ThreadID
		if !w.mentionRoom(thread) && w.generation != nil && item.Phase == "received" && !item.OwnerModelReview && !item.AggregateUntil.IsZero() && strings.HasSuffix(thread, "@chatroom") && !w.pendingConversationThread(thread) && w.generation.canGenerate() {
			ids := map[string]bool{}
			for j := i; j < len(w.runtime.Inbox); j++ {
				next := &w.runtime.Inbox[j]
				if next.Phase == "received" && !next.Backlog && !next.OwnerModelReview && !next.ToolStarted && next.Event.Data.ThreadID == thread && next.Event.Data.Direction == "incoming" && next.AggregateUntil.Equal(item.AggregateUntil) && !time.Now().Before(next.RetryAfter) {
					ids[next.Event.Data.MessageID] = true
				}
			}
			if len(ids) > 1 && ids[item.Event.Data.MessageID] {
				if err := w.processConversationBatch(ctx, thread, ids); err != nil {
					return err
				}
				continue
			}
		}
		item.Phase = "processing"
		if err := w.saveRuntime(); err != nil {
			return err
		}
		w.recovering = w.config.Options.RecoverBacklog
		w.handle(ctx, item.Event)
		w.recovering = false
		if w.persistErr != nil {
			return w.persistErr
		}
		if ctx.Err() != nil {
			return nil
		}
		if item.Phase == "processing" {
			w.activity(Record{Event: "message_processed", Category: "decision", ThreadID: item.Event.Data.ThreadID, MessageID: item.Event.Data.MessageID, Reason: "processed_without_reply", Status: "completed"})
			w.queuePhase(item.Event.Data.MessageID, "completed")
		}
	}
	return w.persistErr
}
func (w *Worker) runDurable(ctx context.Context, path string, state checkpoint) error {
	if err := w.loadRuntime(state.ServerID); err != nil {
		return err
	}
	if info := w.queueSnapshot.files[0]; info != nil && info.Size() >= MaxDeliveryCheckpointBytes*4/5 {
		if err := w.pruneInbox(); err != nil {
			return err
		}
		if err := w.saveRuntime(); err != nil {
			return err
		}
	}
	if err := w.drainReplayRequests(ctx); err != nil {
		return err
	}
	if err := w.drainManualCompletions(ctx); err != nil {
		return err
	}
	w.enableGenerations()
	defer w.closeGenerations()
	defer w.suspendMedia()
	w.recoverFollowups()
	w.applyDeliveryCancellations()
	if w.persistErr != nil {
		return w.persistErr
	}
	for i := range w.runtime.Inbox {
		item := &w.runtime.Inbox[i]
		if item.ToolStarted && (item.Phase == "tool_running" || item.Phase == "processing" || item.Phase == "model_running") {
			item.Phase = "interrupted"
			w.activity(Record{Event: "tool_task_interrupted", Category: "error", ThreadID: item.Event.Data.ThreadID, MessageID: item.Event.Data.MessageID, Reason: "tool_task_interrupted_not_replayed", Status: "interrupted"})
			continue
		}
		// A process crash can persist processing before the generation actor
		// records whether a tool was entered.  Leave no such item stranded in
		// the UI.  Without a tool checkpoint it is safe to replay the model from
		// the durable incoming message.  With one, the branch above preserves
		// the no-replay boundary.
		if item.Phase == "processing" || item.Phase == "model_running" {
			item.Phase = "received"
		}
		if item.Phase != "sending" {
			continue
		}
		tracked := false
		pending, accepted := false, false
		for _, p := range w.runtime.Plans {
			if p.Input.TraceID == item.Event.Data.MessageID {
				tracked = true
				pending = pending || !p.terminal()
				accepted = accepted || len(p.Sent) > 0
			}
		}
		for _, d := range w.runtime.Deliveries {
			if d.Trace == item.Event.Data.MessageID && d.Bubble >= 0 {
				tracked = true
				accepted = accepted || d.State == "accepted"
				pending = pending || d.State != "accepted" && d.State != "stopped"
			}
		}
		for _, d := range w.runtime.Media {
			if d.Trace == item.Event.Data.MessageID {
				tracked = true
				accepted = accepted || d.State == "accepted"
				pending = pending || !d.terminal()
			}
		}
		for _, r := range w.runtime.MediaReplies {
			if r.Trace == item.Event.Data.MessageID {
				tracked = true
				pending = pending || !r.terminal()
			}
		}
		if tracked && !pending {
			if accepted {
				item.Phase = "replied"
			} else {
				item.Phase = "failed"
			}
		}
		if !tracked {
			item.Phase = "needs_review"
			w.activity(Record{Event: "message_interrupted_after_send", Category: "error", ThreadID: item.Event.Data.ThreadID, MessageID: item.Event.Data.MessageID, Reason: "interrupted_media_or_legacy_send_check_receipt", Status: "needs_review"})
		}
	}
	if err := w.saveRuntime(); err != nil {
		return err
	}
	marker := filepath.Join(w.config.StateDir, "checkpoint.json.queue")
	if _, e := os.Stat(marker); errors.Is(e, os.ErrNotExist) {
		if e = atomicState(marker, true); e != nil {
			return e
		}
	} else if e != nil {
		return e
	}
	if err := w.resumePausedPublicVideos(ctx); err != nil {
		return err
	}
	if w.config.Options.RecoverBacklog {
		if _, ok := w.model.(*companion.Engine); ok {
			if err := w.captureStartupUnread(ctx, path, &state); err != nil {
				return err
			}
		}
	}
	if err := w.drainInbox(ctx); err != nil {
		return err
	}
	peekedInterruptions := map[string]bool{}
	for ctx.Err() == nil {
		if err := w.drainReplayRequests(ctx); err != nil {
			return err
		}
		if err := w.drainManualCompletions(ctx); err != nil {
			return err
		}
		w.applyDeliveryCancellations()
		if w.persistErr != nil {
			return w.persistErr
		}
		w.collectGenerations(ctx)
		w.adoptMediaSeeds()
		if w.draining() {
			// During an update, do not start a new model task or advance the
			// cursor. Still allow fresh stop/change-song controls to cancel the
			// current voice, so a graceful update cannot make it uninterruptible.
			w.peekVoiceInterruptions(ctx, state.Cursor, peekedInterruptions)
			w.reviewActiveGenerations(ctx)
			w.drainGenerations(ctx)
			w.reconcileMedia(ctx)
			w.reconcileMediaReplies(ctx)
			if w.persistErr != nil {
				return w.persistErr
			}
			if !w.pendingMedia() && (w.generation == nil || w.generation.occupied() == 0) {
				return nil
			}
			w.waitGeneration(ctx, time.Second)
			continue
		}
		w.reportSync(state.Cursor)
		page, err := w.source.Events(ctx, state.Cursor)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		for _, event := range page.Items {
			duplicate := state.contains(event.Data.MessageID)
			for _, item := range w.runtime.Inbox {
				if item.Event.Data.MessageID == event.Data.MessageID {
					duplicate = true
					break
				}
			}
			if event.Kind == "message.committed" && event.Data.Origin == "local_send" && event.Data.MessageID != "" && !duplicate && w.hasPausedDelivery(event.Data.ThreadID) {
				readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				message, readErr := w.source.Message(readCtx, event.Data.MessageID)
				cancel()
				if readErr == nil && message.ThreadID == event.Data.ThreadID && message.Direction == "outgoing" {
					w.reconcilePausedOutgoing(ctx, message)
					if w.persistErr != nil {
						return w.persistErr
					}
				}
			}
			if retain, approved := w.admitEvent(ctx, event, duplicate); retain {
				if len(w.runtime.Inbox) >= 4000 {
					if err := w.pruneInbox(); err != nil {
						return err
					}
					if len(w.runtime.Inbox) >= 5000 {
						return errors.New("inbox full; no message cursor discarded")
					}
				}
				now := time.Now().UTC()
				item := inboxItem{Event: event, Phase: "received", Updated: now, ReceivedAt: now, RecallGeneration: w.mentionRecallGeneration(event.Data.ThreadID)}
				queueParent := ""
				pending := w.pendingConversationThread(event.Data.ThreadID)
				if c, ok := w.model.(*companion.Engine); ok && c.Config.ConversationConfig().Enabled && !pending && !w.mentionRoom(event.Data.ThreadID) {
					item.AggregateUntil = w.collectionDeadline(event.Data.ThreadID, item.Updated, c.Config.ConversationConfig().CollectionWindow(event.Data.ThreadID))
					if !item.AggregateUntil.IsZero() && strings.HasSuffix(event.Data.ThreadID, "@chatroom") {
						item.CollectedAt = item.Updated
						if event.Data.Direction == "incoming" {
							for _, prior := range w.runtime.Inbox {
								if prior.Phase == "received" && prior.Event.Data.ThreadID == event.Data.ThreadID && prior.Event.Data.Direction == "incoming" && prior.AggregateUntil.Equal(item.AggregateUntil) {
									queueParent = prior.Event.Data.MessageID
									break
								}
							}
						}
					}
				}
				if pending && queueParent == "" && event.Data.Direction == "incoming" && strings.HasSuffix(event.Data.ThreadID, "@chatroom") {
					queueParent = w.pendingQueueParent(event.Data.ThreadID)
				}
				w.runtime.Inbox = append(w.runtime.Inbox, item)
				if err = w.saveRuntime(); err != nil {
					return err
				}
				if approved && !w.mentionRoom(event.Data.ThreadID) {
					w.activity(Record{Event: "message_queued", Category: "received", ThreadID: event.Data.ThreadID, MessageID: event.Data.MessageID, RelatedMessageID: queueParent, Status: "queued", Reason: "durable_inbox", Origin: "wechat"})
				}
			}
			state.Cursor = event.Cursor
			if event.Kind == "message.committed" && event.Data.MessageID != "" && !duplicate {
				state.remember(event.Data.MessageID)
			}
		}
		if len(page.Items) > 0 {
			if err = saveCheckpoint(path, state); err != nil {
				return err
			}
		}
		if len(page.Items) < 100 {
			for _, p := range w.runtime.Plans {
				p.InboxChecked = true
			}
		}
		if err = w.drainInbox(ctx); err != nil {
			return err
		}
		// Exhaust the current event pages before any old result/caption is
		// submitted. A stop request on page two is already-arrived context too.
		if len(page.Items) >= 100 {
			continue
		}
		// Consume all already-arrived interruptions before starting an explicit
		// host continuation, just as with deferred media and captions below.
		w.processHostMediaResume(ctx)
		if w.persistErr != nil {
			return w.persistErr
		}
		w.reviewActiveGenerations(ctx)
		w.drainGenerations(ctx)
		// Read new instructions before emitting deferred old captions. In
		// particular, a queued change-song request must stop the old job first.
		w.reconcileMedia(ctx)
		w.reconcileMediaReplies(ctx)
		w.reconcileDeliveries(ctx)
		if w.persistErr != nil {
			return w.persistErr
		}
		w.checkPreviousReceipts(ctx)
		if w.persistErr != nil {
			return w.persistErr
		}
		w.reconcileUtterancePlans(ctx)
		if w.persistErr != nil {
			return w.persistErr
		}
		if !w.draining() {
			w.tickCharacter(ctx)
		}
		w.waitGeneration(ctx, w.config.PollInterval)
	}
	return nil
}

func (w *Worker) peekVoiceInterruptions(ctx context.Context, cursor string, seen map[string]bool) {
	active := map[string]bool{}
	if w.generation != nil {
		for thread, j := range w.generation.jobs {
			if j.resourceKind == "voice" {
				active[thread] = true
			}
		}
	}
	for _, d := range w.runtime.Media {
		if d.Kind == "voice" && !d.terminal() && !d.UserCancelled {
			active[d.Input.Thread] = true
		}
	}
	if len(active) == 0 {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	page, err := w.source.Events(readCtx, cursor)
	if err != nil {
		return
	}
	for _, event := range page.Items {
		if !active[event.Data.ThreadID] || seen[event.Data.MessageID] || event.Kind != "message.committed" || event.Data.Origin == "local_send" {
			continue
		}
		if ok, _ := w.admitThread(readCtx, event.Data.ThreadID); !ok {
			continue
		}
		message, err := w.source.Message(readCtx, event.Data.MessageID)
		if err != nil || message.ThreadID != event.Data.ThreadID || message.Direction != event.Data.Direction {
			continue
		}
		if message.Direction != "incoming" && message.ThreadID != "filehelper" {
			continue
		}
		seen[event.Data.MessageID] = true
		stoppedVoice := w.stopRequestedVoice(readCtx, message)
		if stoppedVoice && !replacesVoice(message.Body) {
			// Do not append a plain cancellation to an active generation.  The
			// stop has already been durably applied; a replacement is the only
			// interruption which needs to continue into normal intent handling.
			continue
		}
		if w.generation != nil {
			working := quotedPlainBody(message)
			if _, eligible := w.prompt(working, time.Now()); eligible {
				w.deferBusyGeneration(readCtx, working)
			}
		}
		if readCtx.Err() != nil {
			return
		}
	}
}
func inboxActivePhase(phase string) bool {
	switch phase {
	case "received", "processing", "read_pending", "sending", "model_running", "retrying_model", "tool_running", "following", "backlog_grouped", "waiting_tool_retry", "retrying_tool", "needs_review", "interrupted", "blocked":
		return true
	}
	return false
}
