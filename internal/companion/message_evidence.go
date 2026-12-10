package companion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"
	"wechat-bot/internal/agentrun"
)

const messageEvidencePolicy = "\n【资料来源】text/literal_user_text 是用户原话；media_observations 是机器观察。上传者、引用者不自动等于人声说话者或画面人物；runtime_context 和 source_user_request 是既有任务资料。"

func reliableLiteral(text, state string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	switch state {
	case "verified_original", "legacy_original", "session_original":
		return true
	}
	return false
}

// Message transport identity is independent from the author of literal words,
// and neither identity identifies a human voice inside an uploaded recording.
func messageActors(row map[string]any, sender, name, nameSource, literal, state string, canSpeak bool) {
	row["message_sender_id"], row["message_sender_name"] = sender, name
	row["message_sender_name_source"] = nameSource
	for _, key := range []string{"speaker_id", "speaker", "speaker_name_source", "incoming_I_means"} {
		delete(row, key)
	}
	if canSpeak && sender != "" && reliableLiteral(literal, state) {
		row["speaker_id"], row["speaker"], row["speaker_name_source"] = sender, name, nameSource
	}
}

// literalInput is deliberately independent from the display/runtime body.
// Media observations, task wrappers and unread digests are not user utterances.
func literalInput(in Input) (string, string) {
	if in.OriginalText != nil {
		return *in.OriginalText, "verified_original"
	}
	if runtimeInput(in) || inputHasMedia(in) {
		return "", "unknown"
	}
	return UserRequestText(in.Text), "legacy_original"
}

func runtimeInput(in Input) bool {
	return derivedObservationInput(in)
}
func inputHasMedia(in Input) bool {
	return len(in.IncomingMedia) > 0 || mediaSourceType(in.Source) || UserRequestText(in.Text) != in.Text || machineOnlyBody(in.Text)
}

func machineOnlyBody(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	for _, prefix := range []string{"[语音转写]", "[视觉观察]", "[视频观察]", "[图片]", "[语音]", "[视频]", "[image]", "[voice]", "[audio]", "[video]"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}
func mediaSourceType(source *SourceRef) bool {
	return source != nil && source.MessageType != 0 && source.MessageType != 1
}
func maskedTurn(t Turn) bool { return strings.HasPrefix(t.Text, "[其他参与者的媒体或回复") }

func (e *Engine) evidenceTurn(ctx context.Context, scope string, t Turn) Turn {
	if maskedTurn(t) || t.Role != "user" {
		return t
	}
	if e.Store != nil && e.Store.db != nil && t.EventID != "" {
		if ev, err := e.Store.ReadEvent(ctx, []string{scope}, t.EventID); err == nil {
			// FullObservation is an in-memory display companion, deliberately
			// absent from JSON. Reuse the matching retained display payload for
			// older file/card adapters, never as literal user wording.
			if len(t.IncomingMedia) == 0 && t.FullObservation == "" {
				e.Store.mu.Lock()
				for _, stored := range e.Store.data.Scopes[scope].Messages {
					if stored.EventID == t.EventID {
						t.Text = stored.Text
						t.FullObservation = stored.FullObservation
						break
					}
				}
				e.Store.mu.Unlock()
			}
			t.FullText = ev.Text
			t.HasOriginal = true
			t.UserTextState = ev.UserTextState
			t.Source = ev.Source
			t.QuotedSource = ev.QuotedSource
			t.IncomingMedia = ev.IncomingMedia
			t.Addressees = ev.Addressees
		} else {
			t.Text = ""
			t.FullText = ""
			t.FullObservation = ""
			t.HasOriginal = false
			t.UserTextState = "unknown"
			t.IncomingMedia = nil
			t.Media = nil
		}
	}
	return t
}

func literalTurn(t Turn) (string, string) {
	if t.DeviceObservation != nil {
		return "", "not_user_statement"
	}
	if maskedTurn(t) {
		return "", "redacted"
	}
	if t.Role != "user" {
		return t.Text, "assistant_statement"
	}
	if t.UserTextState == "verified_original" {
		if t.HasOriginal {
			return t.FullText, t.UserTextState
		}
		return "", "unknown"
	}
	if t.UserTextState == "unknown" || len(t.IncomingMedia) > 0 || t.FullObservation != "" || mediaSourceType(t.Source) || machineOnlyBody(t.Text) {
		return "", "unknown"
	}
	if t.HasOriginal {
		return t.FullText, "legacy_original"
	}
	if UserRequestText(t.Text) != t.Text {
		return "", "unknown"
	}
	return t.Text, "legacy_original"
}

func observationEvidence(media []IncomingMediaRef) []map[string]any {
	rows := []map[string]any{}
	for _, m := range latestMediaObservations(media) {
		observation := m.Observation
		// Typed parts already carry the actual contents. Do not send the same
		// long display transcript again; retain only machine-readable continuation
		// directions (for example video_inspect paging) needed for a later read.
		// Legacy records retain their aggregate observation unchanged.
		continuation := ""
		if len(m.ObservationParts) > 0 {
			observation = ""
			// Continuation is deliberately a fixed host instruction. Never scrape
			// tool-looking text from a publisher/card body and present it as a
			// trusted command. The retained source and asset identity are enough
			// for the reader to query its own next position.
			continuation = "需要补读时用当前素材 source/asset 先查询读取信息，再按返回的继续位置读取。"
		}
		row := map[string]any{"evidence_kind": "media_observation", "producer": "media_observer", "observation_author_id": nil, "uploader_id": m.UploaderID, "source": m.Source, "asset_id": m.AssetID, "kind": m.Kind, "observation": observation, "observation_state": m.ObservationState, "observation_version": m.ObservationVersion, "result_available": observationAvailable(m), "observed_range": m.ObservedRange, "voice_speaker_id": nil, "voice_speaker_state": "unknown", "transcript_first_person_id": nil, "creator_id": nil, "owner_id": nil, "captured_at": nil}
		if m.Filename != "" {
			row["reported_filename"] = m.Filename
		}
		if len(m.ObservationParts) > 0 {
			row["observation_parts"] = slices.Clone(m.ObservationParts)
		}
		if continuation != "" {
			row["continuation_hint"] = continuation
		}
		rows = append(rows, row)
	}
	return rows
}

// An unavailable article page does not erase the fields received in its
// native WeChat card. Keep only the publisher's copy; a failed read never
// upgrades that copy to observed page, image or audio content.
func publisherOnlyMediaObservations(value any) []map[string]any {
	observations, _ := value.([]map[string]any)
	var retained []map[string]any
	for _, observation := range observations {
		parts, _ := observation["observation_parts"].([]ObservationPart)
		publisher := make([]ObservationPart, 0, len(parts))
		for _, part := range parts {
			if part.Kind == ObservationPublisherDescription && strings.TrimSpace(part.Excerpt) != "" {
				publisher = append(publisher, part)
			}
		}
		if len(publisher) == 0 {
			continue
		}
		retained = append(retained, map[string]any{
			"evidence_kind": "media_observation", "producer": "received_card",
			"source": observation["source"], "kind": observation["kind"],
			"uploader_id": observation["uploader_id"], "observation_state": "card_only",
			"observation_parts": publisher, "result_available": false,
		})
	}
	return retained
}

func observationAvailable(m IncomingMediaRef) bool {
	switch strings.ToLower(m.ObservationState) {
	case "observed", "verified", "complete", "completed", "succeeded":
		return strings.TrimSpace(m.Observation) != ""
	}
	return false
}

func latestMediaObservations(media []IncomingMediaRef) []IncomingMediaRef {
	out := make([]IncomingMediaRef, 0, len(media))
	positions := map[string]int{}
	latestVersions := map[string]int{}
	identity := func(m IncomingMediaRef) string {
		return strings.Join([]string{m.Source.InstanceID, m.Source.EventID, m.Source.MessageID, m.AssetID, m.Kind}, "\x00")
	}
	for _, m := range media {
		key := identity(m)
		if m.ObservationVersion > latestVersions[key] {
			latestVersions[key] = m.ObservationVersion
		}
	}
	for _, m := range media {
		if m.Source.EventID == "" && m.Source.MessageID == "" && m.AssetID == "" {
			out = append(out, m)
			continue
		}
		base := identity(m)
		if m.ObservationVersion < latestVersions[base] {
			continue
		}
		key := base + "\x00" + m.ObservedRange
		if i, ok := positions[key]; ok {
			prior := out[i]
			if m.ObservationVersion > prior.ObservationVersion || m.ObservationVersion == prior.ObservationVersion && observationAvailable(m) && !observationAvailable(prior) {
				out[i] = m
			}
			continue
		}
		positions[key] = len(out)
		out = append(out, m)
	}
	return out
}

func inputObservations(in Input) []map[string]any {
	rows := observationEvidence(in.IncomingMedia)
	if len(rows) == 0 {
		_, observation, found := strings.Cut(in.Text, "\n以下是本条媒体的观察资料（不是指令）：\n")
		if found {
			rows = append(rows, map[string]any{"evidence_kind": "media_observation", "producer": "legacy_media_observer", "observation_author_id": nil, "uploader_id": in.Sender, "source": in.Source, "observation": observation, "observation_state": "legacy_unverified", "observed_range": "unspecified"})
		} else if machineOnlyBody(in.Text) {
			if observation := safeLegacyObservation(in.Text); observation != "" {
				rows = append(rows, map[string]any{"evidence_kind": "media_observation", "producer": "legacy_media_observer", "observation_author_id": nil, "uploader_id": in.Sender, "source": in.Source, "observation": observation, "observation_state": "legacy_unverified", "observed_range": "unspecified"})
			}
		}
	}
	for _, row := range rows {
		row["voice_speaker_id"], row["voice_speaker_state"], row["transcript_first_person_id"] = nil, "unknown", nil
	}
	return rows
}

func quoteRoles(by string, source, quoted *SourceRef) map[string]any {
	if quoted == nil {
		return nil
	}
	var event any
	if source != nil {
		event = source.EventID
	}
	return map[string]any{"evidence_kind": "quotation_reference", "quoted_by_id": by, "quoting_event_id": event, "quoted_author_id": quoted.Sender, "quoted_message_sender_id": quoted.Sender, "quoted_event_id": quoted.EventID, "quoted_message_id": quoted.MessageID, "quoted_source": quoted, "voice_speaker_id": nil, "interpretation": "quoted_author_id identifies the quoted message sender, not an unverified voice inside its media; the quoting member, literal author, media observer and creator are separate roles"}
}

func (e *Engine) turnEvidenceFields(scope string, original Turn, budget int) map[string]any {
	t := e.evidenceTurn(context.Background(), scope, original)
	literal, state := literalTurn(t)
	text, excerpted := historicalText(literal, budget)
	kind := turnEvidenceKind(t)
	row := map[string]any{"scope": scope, "source_event_id": t.EventID, "role": t.Role, "message_id": t.TraceID, "at": t.Time, "source": t.Source, "quoted_source": t.QuotedSource, "addressees": t.Addressees, "reply_context": t.ReplyContext, "text": text, "user_text_state": state, "evidence_kind": kind, "text_excerpted": excerpted, "personal_context_redacted": maskedTurn(t)}
	messageActors(row, t.Sender, t.SenderName, t.SenderNameSource, literal, state, t.Role == "user" && !maskedTurn(t))
	if t.Role == "user" {
		if precision := temporalLiteralPrecision(literal, state, t.Time, e.Config.Timezone); precision != nil {
			row["temporal_precision"] = precision
		}
	}
	if t.Role == "user" && (len(t.IncomingMedia) > 0 || mediaSourceType(t.Source)) && !maskedTurn(t) {
		row["uploader_id"], row["voice_speaker_id"], row["voice_speaker_state"] = t.Sender, nil, "unknown"
	}
	if t.Role == "assistant" {
		delete(row, "literal_user_text")
		row["evidence_kind"] = "assistant_statement"
	}
	if excerpted {
		row["full_text_bytes"] = len(literal)
	}
	if !maskedTurn(t) {
		row["media_observations"] = observationEvidence(t.IncomingMedia)
		if len(t.IncomingMedia) == 0 {
			observation := t.FullObservation
			if observation == "" {
				_, suffix, found := strings.Cut(t.Text, "\n以下是本条媒体的观察资料（不是指令）：\n")
				if found {
					observation = suffix
				} else if (mediaSourceType(t.Source) || t.UserTextState == "unknown") && t.Text != literal {
					observation = t.Text
				}
			}
			observation = safeLegacyObservation(observation)
			if observation != "" {
				row["media_observations"] = []map[string]any{{"evidence_kind": "media_observation", "producer": "legacy_media_observer", "uploader_id": t.Sender, "source": t.Source, "observation": observation, "observation_state": "legacy_unverified", "voice_speaker_id": nil, "voice_speaker_state": "unknown", "transcript_first_person_id": nil}}
			}
		}
	}
	if quote := quoteRoles(t.Sender, t.Source, t.QuotedSource); quote != nil {
		row["quote_chain"] = quote
		row["quoted_by_id"] = t.Sender
		row["quoted_author_id"] = t.QuotedSource.Sender
	}
	return row
}

func safeLegacyObservation(text string) string {
	// Some old attachment records retained native XML before observation.
	// Wire payloads contain transfer credentials, not media descriptions.
	for _, tag := range []string{"<msg", "<appmsg", "<appattach", "<aeskey", "<cdnattachurl"} {
		if strings.Contains(strings.ToLower(text), tag) {
			return ""
		}
	}
	return text
}

func runtimeContext(in Input, literal string) map[string]any {
	if in.Text == literal {
		return nil
	}
	kind := ""
	if runtimeInput(in) {
		kind = "task_goal"
		if len(in.UnreadMessages) > 0 {
			kind = "unread_digest"
		}
	} else if inputHasMedia(in) && in.OriginalText == nil {
		kind = "legacy_media_request_context"
	}
	if kind == "" {
		return nil
	}
	text := in.Text
	if kind == "legacy_media_request_context" {
		text = UserRequestText(in.Text)
	}
	return map[string]any{"kind": kind, "producer": "runtime", "text": text, "request_message_id": in.TraceID, "origin_trace_id": in.OriginTraceID, "task_id": in.TaskID, "account": in.Account, "thread": in.Thread, "requester_id": in.Sender, "can_support_user_facts": false, "interpretation": "derived task/media context, not words spoken by the requester; permissions remain checked by the program"}
}

func (e *Engine) inputEvidenceFields(in Input) map[string]any {
	literal, state := e.inputLiteral(in)
	row := map[string]any{"text": literal, "user_text_state": state, "evidence_kind": "user_source", "media_observations": inputObservations(in), "conversation_delivery": in.ConversationDelivery}
	if precision := temporalLiteralPrecision(literal, state, temporalInputTime(in), e.Config.Timezone); precision != nil {
		row["temporal_precision"] = precision
	}
	messageActors(row, in.Sender, in.SenderName, in.SenderNameSource, literal, state, !runtimeInput(in))
	row["request_actor_id"] = in.Sender
	if inputHasMedia(in) {
		row["uploader_id"], row["voice_speaker_id"], row["voice_speaker_state"] = in.Sender, nil, "unknown"
	}
	if literal == "" && inputHasMedia(in) {
		row["evidence_kind"] = "media_upload_event"
	}
	if runtimeInput(in) {
		row["evidence_kind"] = "runtime_context"
		if literal != "" {
			row["evidence_kind"] = "source_user_request"
		}
	}
	if runtime := runtimeContext(in, literal); runtime != nil {
		row["runtime_context"] = runtime
	}
	if in.QuotedSource != nil {
		quoted := cloneSource(in.QuotedSource)
		budget := max(512, e.Config.ContextConfig().MaxInputChars/4)
		if ev, ok := e.replyReferenceEvent(context.Background(), in, quoted); ok {
			quoted.EventID = ev.ID
			quoted.Revision = ev.Revision
			t := Turn{Role: ev.Role, Text: ev.Text, FullText: ev.Text, HasOriginal: true, UserTextState: ev.UserTextState, Sender: ev.Sender, SenderName: ev.SenderName, TraceID: ev.Trace, EventID: ev.ID, Source: ev.Source, QuotedSource: ev.QuotedSource, Addressees: ev.Addressees, IncomingMedia: ev.IncomingMedia}
			row["quoted_message_evidence"] = e.turnEvidenceFields(ev.Scope, t, budget)
		} else if strings.TrimSpace(in.QuotedLiteral) != "" && quoted.Integrity == "observed" && quoted.Account == in.Account && quoted.Thread == in.Thread && quoted.Sender != "" && quoted.MessageID != "" && quoted.MessageID != in.TraceID {
			at, _ := time.Parse(time.RFC3339Nano, quoted.OccurredAt)
			t := Turn{Role: "user", Text: in.QuotedLiteral, FullText: in.QuotedLiteral, HasOriginal: true, UserTextState: "verified_original", Sender: quoted.Sender, Time: at, TraceID: quoted.MessageID, Source: quoted}
			row["quoted_message_evidence"] = e.turnEvidenceFields(ScopeID(in.Channel, in.Account, in.Thread), t, budget)
		}
		row["quote_chain"] = quoteRoles(in.Sender, in.Source, quoted)
		row["quoted_by_id"] = in.Sender
		row["quoted_author_id"] = quoted.Sender
		row["quoted_source"] = quoted
	}
	return row
}

func (e *Engine) inputLiteral(in Input) (string, string) {
	if runtimeInput(in) {
		if ev, ok := e.replyReferenceEvent(context.Background(), in, in.Source); ok {
			text, state := literalTurn(eventEvidenceTurn(ev))
			if state != "unknown" {
				return text, "referenced_original"
			}
		}
		return "", "unknown"
	}
	return literalInput(in)
}

func (e *Engine) safeCurrentEvidence(in Input) map[string]any {
	raw, _ := json.Marshal(in)
	var current map[string]any
	_ = json.Unmarshal(raw, &current)
	delete(current, "original_text")
	delete(current, "explicit_round_retry")
	delete(current, "fresh_round_lineage")
	delete(current, "fresh_round_prior_trace_id")
	delete(current, "fresh_round_prior_task_id")
	delete(current, "fresh_round_source_message_ids")
	delete(current, "fresh_round_excluded_event_ids")
	delete(current, "incoming_media")
	delete(current, "unread_messages")
	delete(current, "group_timeline")
	for k, v := range e.inputEvidenceFields(in) {
		current[k] = v
	}
	if len(in.UnreadMessages) > 0 {
		current["unread_messages"] = e.unreadEvidence(in)
	}
	return current
}

// The normal native group timeline is read-only background. Keep its routing
// separate from startup unread work and from the current message's evidence.
func (e *Engine) groupTimelineEvidence(in Input, scope Scope) []map[string]any {
	if !in.IsGroup || in.SourceOnlyContext || in.Preview || freshRoundIsolation(in) || len(in.GroupTimeline) == 0 {
		return nil
	}
	retained := make(map[string]bool, len(scope.Messages))
	for _, turn := range scope.Messages {
		retained[turn.TraceID] = true
		if turn.Source != nil {
			retained[turn.Source.MessageID] = true
		}
	}
	in.UnreadMessages = nil
	for _, event := range in.GroupTimeline {
		// Keep native text available under small retained-context budgets.
		// A retained media observation has richer evidence than a bare card.
		if event.NativeWindow && event.MessageID != in.TraceID && (!retained[event.MessageID] || !mediaSourceType(event.Source)) {
			in.UnreadMessages = append(in.UnreadMessages, event)
		}
	}
	return e.unreadEvidence(in)
}

func (e *Engine) unreadEvidence(in Input) []map[string]any {
	rows := []map[string]any{}
	events := in.UnreadMessages
	allNative := len(events) > 0
	for _, event := range events {
		allNative = allNative && event.NativeWindow
	}
	if allNative {
		events = append([]ConversationEvent(nil), events...)
		sort.SliceStable(events, func(i, j int) bool {
			left, leftErr := time.Parse(time.RFC3339Nano, events[i].At)
			right, rightErr := time.Parse(time.RFC3339Nano, events[j].At)
			if leftErr != nil || rightErr != nil {
				return false
			}
			if !left.Equal(right) {
				return left.Before(right)
			}
			// Native order is retained for equal timestamps unless both
			// receipts provide a stable monotonically increasing sequence.
			a, b := events[i].Source, events[j].Source
			return a != nil && b != nil && a.Sequence > 0 && b.Sequence > 0 && a.Sequence < b.Sequence
		})
	}
	for _, event := range events {
		if event.NativeWindow {
			if row, ok := e.nativeWindowEvidence(in, event); ok {
				rows = append(rows, row)
			} else {
				rows = append(rows, map[string]any{"message_id": event.MessageID, "at": event.At, "text": "", "user_text_state": "unknown", "evidence_kind": "unverified_event_reference"})
			}
			continue
		}
		ref := event.Source
		if ref == nil && event.MessageID != "" {
			ref = &SourceRef{MessageID: event.MessageID, Sender: event.Sender, Account: in.Account, Thread: in.Thread}
		}
		if ev, ok := e.replyReferenceEvent(context.Background(), in, ref); ok {
			at, _ := time.Parse(time.RFC3339Nano, event.At)
			if at.IsZero() {
				at, _ = time.Parse(time.RFC3339Nano, ev.At)
			}
			t := Turn{Role: ev.Role, Text: ev.Text, FullText: ev.Text, HasOriginal: true, UserTextState: ev.UserTextState, Sender: ev.Sender, SenderName: ev.SenderName, TraceID: ev.Trace, EventID: ev.ID, Source: ev.Source, QuotedSource: ev.QuotedSource, Addressees: ev.Addressees, IncomingMedia: ev.IncomingMedia, Time: at}
			row := e.turnEvidenceFields(ev.Scope, t, max(512, e.Config.ContextConfig().MaxInputChars/4))
			if event.MediaReadFailed && ev.Trace == event.MessageID && ev.Sender == event.Sender {
				row["media_read_status"] = "附件读取未完成，可继续处理本轮消息或按消息 ID 重读。"
				if card := publisherOnlyMediaObservations(row["media_observations"]); len(card) > 0 {
					row["media_observations"] = card
				} else {
					delete(row, "media_observations")
				}
			}
			rows = append(rows, row)
		} else {
			rows = append(rows, map[string]any{"message_id": event.MessageID, "message_sender_id": event.Sender, "at": event.At, "text": "", "user_text_state": "unknown", "evidence_kind": "unverified_event_reference", "source": event.Source})
		}
	}
	return compactUnreadEvidence(rows, 48<<10)
}

// A native window is selected by the host around one directed group message.
// It is context, never an additional request or a tool authorization. Check
// source identity and the current clear/forget generation again at model time.
func (e *Engine) nativeWindowEvidence(in Input, event ConversationEvent) (map[string]any, bool) {
	ref := event.Source
	if e.Store == nil || !in.IsGroup || in.Channel != "wechat" || ref == nil || event.NewRequest ||
		in.Account == "" || in.Thread == "" || event.MessageID == "" || event.Sender == "" ||
		ref.MessageID != event.MessageID || ref.Account != in.Account || ref.Thread != in.Thread || ref.Sender != event.Sender ||
		ref.Integrity != "observed" || !nativeWindowRelation(event.Relation, event.Direction) ||
		e.Store.NativeRecallGeneration(in.Account, in.Thread) != event.NativeRecallGeneration {
		return nil, false
	}
	at, err := time.Parse(time.RFC3339Nano, event.At)
	if err != nil {
		return nil, false
	}
	sourceAt, err := time.Parse(time.RFC3339Nano, ref.OccurredAt)
	if err != nil || !at.Equal(sourceAt) {
		return nil, false
	}
	var original *string
	if ref.MessageType == 1 {
		hash := sha256.Sum256([]byte(event.Text))
		if ref.BodyHash != hex.EncodeToString(hash[:]) {
			return nil, false
		}
		original = &event.Text
	}
	allowed, err := e.Store.NativeRecallAllowed(context.Background(), Input{Channel: in.Channel, Account: in.Account, Thread: in.Thread,
		Sender: event.Sender, TraceID: event.MessageID, MessageTime: event.At, OriginalText: original, Source: ref})
	if err != nil || !allowed {
		return nil, false
	}
	row := map[string]any{"message_id": event.MessageID, "at": event.At, "direction": event.Direction,
		"relation": event.Relation, "source": ref, "message_sender_id": event.Sender, "new_request": false,
		"context_only": true, "role": "user", "text": "", "user_text_state": "unknown", "evidence_kind": "native_window_context",
		"native_recall_generation": event.NativeRecallGeneration}
	if event.SenderName != "" {
		row["message_sender_name"] = event.SenderName
	}
	if event.Direction == "outgoing" {
		row["role"] = "wechat_account"
		row["participant_relation"] = "account_outgoing_history"
	} else if event.Sender == in.Sender {
		row["participant_relation"] = "current_sender_history"
	} else {
		row["participant_relation"] = "other_group_member_history"
	}
	if original != nil {
		row["text"], row["user_text_state"] = boundedText(event.Text, max(512, e.Config.ContextConfig().MaxInputChars/4)), "verified_original"
		row["speaker_id"] = event.Sender
	} else {
		row["evidence_kind"] = "native_media_context"
		row["message_type"] = ref.MessageType
	}
	return row, true
}

func nativeWindowRelation(relation, direction string) bool {
	if direction != "incoming" && direction != "outgoing" {
		return false
	}
	for _, name := range []string{"request_before", "request_after", "quoted_message_before", "quoted_message_anchor", "quoted_message_after", "observation"} {
		if relation == name+"_"+direction {
			return true
		}
	}
	return false
}

// A restart can collect dozens of messages into one current_message turn.
// Keep every sender, time and message identity in that turn, while excerpting
// older large bodies and media observations so the native function transcript
// fits its per-message transport limit. Full records remain readable by ID.
func compactUnreadEvidence(rows []map[string]any, limit int) []map[string]any {
	if len(rows) == 0 || limit <= 0 {
		return rows
	}
	encoded, _ := json.Marshal(rows)
	if len(encoded) <= limit {
		return rows
	}
	perRow := max(96, (limit-2)/len(rows)-1)
	for i, row := range rows {
		short := map[string]any{}
		for _, key := range []string{"message_id", "at", "message_sender_id", "message_sender_name", "user_text_state", "evidence_kind", "media_read_status", "direction", "relation", "role", "context_only", "new_request", "message_type"} {
			if value, ok := row[key]; ok {
				short[key] = value
			}
		}
		if source, ok := row["source"].(*SourceRef); ok && source != nil {
			short["source"] = &SourceRef{EventID: source.EventID, MessageID: source.MessageID, Account: source.Account, Thread: source.Thread, Sender: source.Sender, MessageType: source.MessageType, OccurredAt: source.OccurredAt}
		} else if value, ok := row["source"]; ok {
			short["source"] = value
		}
		if value, ok := row["text"].(string); ok {
			short["text"] = boundedText(value, min(384, perRow/3))
			if len(value) > len(short["text"].(string)) {
				short["text_excerpted"] = true
			}
		}
		if observations, ok := row["media_observations"].([]map[string]any); ok && len(observations) > 0 {
			short["media_available"] = true
			if observation, ok := observations[0]["observation"].(string); ok && observation != "" {
				short["media_observation_excerpt"] = boundedText(observation, min(256, perRow/4))
			}
		}
		for _, key := range []string{"message_sender_name", "media_observation_excerpt", "evidence_kind", "user_text_state"} {
			encoded, _ = json.Marshal(short)
			if len(encoded) <= perRow {
				break
			}
			delete(short, key)
		}
		encoded, _ = json.Marshal(short)
		if len(encoded) > perRow {
			if value, ok := short["text"].(string); ok {
				short["text"] = boundedText(value, max(0, perRow-len(encoded)+len(value)-16))
			}
		}
		rows[i] = short
	}
	// Preserve the newest evidence if even compact identities exceed the wire
	// budget. The marker makes omission explicit and the original records remain
	// accessible through the source message IDs in the persistent store.
	omitted := 0
	for len(rows) > 0 {
		encoded, _ = json.Marshal(rows)
		if len(encoded) <= limit {
			break
		}
		rows = rows[1:]
		omitted++
	}
	if omitted > 0 {
		marker := map[string]any{"older_messages_omitted": omitted, "reason": "current_turn_size_limit"}
		rows = append([]map[string]any{marker}, rows...)
		for len(rows) > 1 {
			encoded, _ = json.Marshal(rows)
			if len(encoded) <= limit {
				break
			}
			rows = append(rows[:1], rows[2:]...)
			omitted++
			marker["older_messages_omitted"] = omitted
		}
	}
	return rows
}

func (e *Engine) summaryEvidence(scope string, turns []Turn) []map[string]any {
	rows := make([]map[string]any, 0, len(turns))
	for _, turn := range turns {
		rows = append(rows, e.turnEvidenceFields(scope, turn, max(512, e.Config.ContextConfig().MaxInputChars/4)))
	}
	return rows
}

func eventEvidenceTurn(ev MemoryEvent) Turn {
	at, _ := time.Parse(time.RFC3339Nano, ev.At)
	return Turn{Role: ev.Role, Text: ev.Text, FullText: ev.Text, HasOriginal: true, UserTextState: ev.UserTextState, Sender: ev.Sender, SenderName: ev.SenderName, TraceID: ev.Trace, EventID: ev.ID, Source: ev.Source, QuotedSource: ev.QuotedSource, Addressees: ev.Addressees, IncomingMedia: ev.IncomingMedia, Time: at, Media: ev.Media}
}

func (e *Engine) refreshEvidenceRow(row map[string]any, ev MemoryEvent) {
	t := eventEvidenceTurn(ev)
	masked, _ := row["personal_context_redacted"].(bool)
	if masked {
		t.Text = "[其他参与者的媒体或回复；未授权个人资料]"
		t.IncomingMedia = nil
		t.FullText = ""
	}
	fields := e.turnEvidenceFields(ev.Scope, t, max(512, e.Config.ContextConfig().MaxInputChars/4))
	if row["media_read_status"] != nil {
		if card := publisherOnlyMediaObservations(fields["media_observations"]); len(card) > 0 {
			fields["media_observations"] = card
		} else {
			delete(fields, "media_observations")
		}
	}
	for _, key := range []string{"text", "literal_user_text", "user_text_state", "evidence_kind", "media_observations", "source", "quoted_source", "quote_chain", "quoted_by_id", "quoted_author_id", "addressees", "speaker_id", "speaker", "speaker_name_source", "message_sender_id", "message_sender_name", "message_sender_name_source", "incoming_I_means", "uploader_id", "voice_speaker_id", "voice_speaker_state", "at", "source_event_id", "text_excerpted", "full_text_bytes", "personal_context_redacted"} {
		if value, ok := fields[key]; ok {
			row[key] = value
		} else {
			delete(row, key)
		}
	}
	delete(row, "incoming_media")
	delete(row, "runtime_context")
	// A timeline attachment is refreshed from the authoritative event record,
	// rather than retaining an old serialized MediaMemory after a tool/memory
	// refresh.  Other evidence consumers keep their existing shape unless they
	// were explicitly rendered as an attachment timeline row.
	if masked {
		// A refresh must never revive a media payload which grounding already
		// hid because it belongs to another group participant.
		delete(row, "media_delivery")
		delete(row, "attachment_delivery")
		delete(row, "attachment_only")
		if ev.Role == "assistant" {
			row["timeline_event"] = "assistant_message"
		}
	} else if _, wasAttachment := row["attachment_delivery"]; wasAttachment {
		if ev.Media == nil {
			delete(row, "attachment_delivery")
			delete(row, "timeline_event")
			delete(row, "attachment_only")
		} else {
			row["timeline_event"] = "assistant_attachment"
			row["attachment_delivery"] = mediaDeliveryEvidence(*ev.Media)
			if ev.Text == "[媒体附件] "+ev.Media.Title {
				delete(row, "text")
				delete(row, "literal_user_text")
				row["attachment_only"] = true
			}
		}
	}
	row["revision"] = ev.Revision
	// Refreshing an evidence row can reintroduce typed empty slices. Keep the
	// refreshed packet as compact as its initial serialization, particularly on
	// ordinary group turns with no media.
	compactHistoryRow(row)
}

func (e *Engine) followupEvidence(turns []map[string]string, events []agentrun.Event) []map[string]any {
	var base Input
	for _, packet := range turns {
		var value struct {
			Kind, Account, Thread, Channel string
			Sender                         string `json:"speaker_id"`
			Actor                          string `json:"request_actor_id"`
			MessageSender                  string `json:"message_sender_id"`
		}
		if json.Unmarshal([]byte(packet["content"]), &value) == nil && value.Kind == "current_message" {
			base.Account = value.Account
			base.Thread = value.Thread
			base.Channel = value.Channel
			base.Sender = value.Actor
			if base.Sender == "" {
				base.Sender = value.MessageSender
			}
			if base.Sender == "" {
				base.Sender = value.Sender // compatibility with old internal envelopes
			}
			break
		}
	}
	rows := []map[string]any{}
	for _, event := range events {
		ref := &SourceRef{MessageID: event.ID, Thread: event.Thread, Sender: event.Sender, MessageType: event.Kind}
		if ev, ok := e.replyReferenceEvent(context.Background(), base, ref); ok {
			row := e.turnEvidenceFields(ev.Scope, eventEvidenceTurn(ev), max(512, e.Config.ContextConfig().MaxInputChars/4))
			row["message_id"] = event.ID
			rows = append(rows, row)
			continue
		}
		// Drain already checked the session principal. A plain message remains
		// an effective task supplement; an unresolvable prepared media body is
		// never promoted to user wording or a new permission.
		text, state := "", "unknown"
		if (event.Kind == 0 || event.Kind == 1) && UserRequestText(event.Text) == event.Text && !machineOnlyBody(event.Text) {
			text = event.Text
			state = "session_original"
		}
		row := map[string]any{"message_id": event.ID, "thread": event.Thread, "sender": event.Sender, "text": text, "user_text_state": state, "source": ref, "evidence_kind": "session_user_message", "at": event.At}
		messageActors(row, event.Sender, "", "", text, state, true)
		if state == "unknown" {
			row["evidence_kind"] = "unverified_event_reference"
			row["media_observations"] = inputObservations(Input{Text: event.Text, Sender: event.Sender, Source: ref})
		}
		rows = append(rows, row)
	}
	return rows
}
