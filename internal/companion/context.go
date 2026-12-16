package companion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/mcptools"
)

type ContextSettings struct {
	AutoCompress   bool `json:"auto_compress"`
	CompressAfter  int  `json:"compress_after"`
	RecentMessages int  `json:"recent_messages"`
	MaxInputChars  int  `json:"max_input_chars"`
}

func ContextDefaults() *ContextSettings { return &ContextSettings{true, 64, 24, 32000} }
func (c Config) ContextConfig() ContextSettings {
	if c.Context == nil {
		return *ContextDefaults()
	}
	return *c.Context
}
func fingerprintTurns(t []Turn) string {
	copy := append([]Turn{}, t...)
	for i := range copy {
		// Resolved nicknames are presentation metadata. Updating them during a
		// model request does not change the facts being summarized.
		copy[i].SenderName, copy[i].SenderNameSource = "", ""
	}
	b, _ := json.Marshal(copy)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func (e *Engine) CompressContext(ctx context.Context, in Input, force bool) (bool, error) {
	return e.compressContext(ctx, in, force, nil)
}

// CompressContextWithGuard is the host-facing variant used for asynchronous
// jobs.  Config is a snapshot captured when an Engine is built, so the guard
// lets the host re-check the live Remember permission immediately before the
// final store transaction.  A revoked permission never commits a summary.
func (e *Engine) CompressContextWithGuard(ctx context.Context, in Input, force bool, guard func() bool) (bool, error) {
	return e.compressContext(ctx, in, force, guard)
}

func (e *Engine) compressContext(ctx context.Context, in Input, force bool, guard func() bool) (bool, error) {
	if in.Preview || !e.Config.Permissions.Remember {
		return false, nil
	}
	if guard != nil && !guard() {
		return false, ErrCompressionPermissionRevoked
	}
	settings := e.Config.ContextConfig()
	if !force && !settings.AutoCompress {
		return false, nil
	}
	release, ok := e.Store.beginCompression(ScopeID(in.Channel, in.Account, in.Thread))
	if !ok {
		return false, ErrCompressionInProgress
	}
	defer release()
	for attempt := 0; attempt < 2; attempt++ {
		changed, err := e.compressSnapshot(ctx, in, force, guard)
		if !errors.Is(err, ErrContextChanged) || ctx.Err() != nil || attempt == 1 {
			return changed, err
		}
	}
	return false, ErrContextChanged
}

func (e *Engine) compressSnapshot(ctx context.Context, in Input, force bool, guard func() bool) (bool, error) {
	if guard != nil && !guard() {
		return false, ErrCompressionPermissionRevoked
	}
	settings := e.Config.ContextConfig()
	scope, err := e.Store.Read(ScopeID(in.Channel, in.Account, in.Thread), e.Config, time.Now())
	if err != nil {
		return false, err
	}
	start := min(scope.CompressedCount, len(scope.Messages))
	end := len(scope.Messages) - settings.RecentMessages
	if end <= start || !force && len(scope.Messages)-start < settings.CompressAfter {
		return false, nil
	}
	// Bounded incremental batches; never load the already compressed prefix.
	if end-start > 100 {
		end = start + 100
	}
	epoch, err := e.Store.RecallEpoch(ctx)
	if err != nil {
		return false, err
	}
	visible := e.Store.Context(in, e.Config, time.Now())
	byID := make(map[string]Turn, len(visible.Messages))
	for _, turn := range visible.Messages {
		byID[turn.EventID] = turn
	}
	selected := make([]Turn, 0, end-start)
	evidence := make([]map[string]any, 0, end-start)
	size := 2
	for i := start; i < end; i++ {
		turn, ok := byID[scope.Messages[i].EventID]
		if !ok || turn.EventID == "" {
			continue
		}
		row := e.turnEvidenceFields(scope.ID, turn, max(512, settings.MaxInputChars/4))
		raw, _ := json.Marshal(row)
		if len(selected) > 0 && size+len(raw) > 50<<10 {
			end = i
			break
		}
		selected = append(selected, turn)
		evidence = append(evidence, row)
		size += len(raw) + 1
	}
	if len(selected) == 0 {
		return false, nil
	}
	// Compression boundaries are indexes in the persisted arrival order. Keep
	// those boundaries intact, but give the model each selected batch in the
	// original message-time order, including late native receipts.
	order := make([]int, len(selected))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		left, right := selected[order[i]], selected[order[j]]
		if !left.Time.Equal(right.Time) {
			return left.Time.Before(right.Time)
		}
		if left.Source != nil && right.Source != nil && left.Source.Sequence > 0 && right.Source.Sequence > 0 {
			return left.Source.Sequence < right.Source.Sequence
		}
		return false
	})
	chronologicalTurns := make([]Turn, len(selected))
	chronologicalEvidence := make([]map[string]any, len(evidence))
	for i, index := range order {
		chronologicalTurns[i], chronologicalEvidence[i] = selected[index], evidence[index]
	}
	selected, evidence = chronologicalTurns, chronologicalEvidence
	var previous contextSummary
	var prior any = visible.Summary
	if json.Unmarshal([]byte(visible.Summary), &previous) == nil && previous.Version == 1 {
		compact := previous
		compact.Sources = nil // Host-side provenance is verified again below.
		prior = compact
	}
	request, _ := json.Marshal(map[string]any{"previous_summary": prior, "new_chronological_messages": evidence})
	chat := e.model.Chat
	if model, ok := e.model.(interface {
		ChatCompression(context.Context, string, []map[string]string) (string, error)
	}); ok {
		chat = model.ChatCompression
	}
	turns := []map[string]string{{"role": "user", "content": string(request)}}
	result, err := chat(ctx, summaryPrompt, turns)
	if err != nil {
		// A summary request can be accepted by the provider and still end with
		// HTTP 200 when the structured output reaches the token limit. The
		// conversation must remain compressible in that case. Keep the verified
		// source-bound events and build a conservative local summary instead of
		// leaving the session in a retry loop forever.
		if d, ok := deepseek.ErrorDiagnostics(err); ok && compressionFallbackCode(d.Code) {
			fallback := verifiedFallbackSummary(selected)
			persistCtx := context.WithoutCancel(ctx)
			if bindErr := e.bindSummarySources(persistCtx, in, &fallback, selected, previous.Sources); bindErr != nil {
				return false, err
			}
			fitFallbackSummary(&fallback)
			if bindErr := e.bindSummarySources(persistCtx, in, &fallback, selected, previous.Sources); bindErr != nil {
				return false, err
			}
			resultBytes, marshalErr := json.Marshal(fallback)
			if marshalErr != nil {
				return false, marshalErr
			}
			result = string(resultBytes)
			// Continue through the normal transaction below so epoch and source
			// checks still protect the write.
		} else {
			return false, err
		}
	}

	validateSummary := func(text string) (contextSummary, error) {
		parsed, err := parseContextSummary(text, true)
		if err != nil {
			return parsed, fmt.Errorf("%w: %s", ErrSummaryInvalid, err)
		}
		return parsed, e.bindSummarySources(context.WithoutCancel(ctx), in, &parsed, selected, previous.Sources)
	}
	parsed, validationErr := validateSummary(result)
	if validationErr != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if !errors.Is(validationErr, ErrSummaryInvalid) && !errors.Is(validationErr, ErrSummarySourceMissing) && !errors.Is(validationErr, ErrSummarySourceInvalid) {
			return false, validationErr
		}
		// One schema repair is a read-only model call. Never commit a partial
		// or malformed summary and never reinterpret it as an instruction.
		turns = append(turns, map[string]string{"role": "assistant", "content": boundedText(result, 28000)}, map[string]string{"role": "user", "content": "摘要校验：" + validationErr.Error() + "。修复JSON并保留原资料事实；字段齐全、空集合[]、version=1，每数组最多20项，总长约2000字符。"})
		if guard != nil && !guard() {
			return false, ErrCompressionPermissionRevoked
		}
		result, err = chat(ctx, summaryPrompt, turns)
		if err != nil {
			return false, err
		}
		if parsed, validationErr = validateSummary(result); validationErr != nil {
			if errors.Is(validationErr, ErrSummaryInvalid) || errors.Is(validationErr, ErrSummarySourceInvalid) {
				// Models occasionally carry a source ID from the retained recent
				// tail into this older compression batch. Drop only claims whose
				// provenance is outside the verified batch, then bind the remaining
				// claims normally. Raw events remain untouched and unsupported facts
				// never become part of the saved summary.
				if candidate, parseErr := parseContextSummary(result, true); parseErr == nil {
					known := map[string]bool{}
					for _, turn := range scope.Messages {
						if turn.Role == "user" && turn.EventID != "" {
							known[turn.EventID] = true
						}
					}
					for _, source := range previous.Sources {
						known[source.EventID] = true
					}
					filter := func(ids []string) []string {
						valid := make([]string, 0, len(ids))
						for _, id := range ids {
							if known[id] {
								valid = append(valid, id)
							}
						}
						return valid
					}
					people := candidate.People[:0]
					for _, item := range candidate.People {
						item.SourceEventIDs = filter(item.SourceEventIDs)
						if len(item.SourceEventIDs) > 0 {
							people = append(people, item)
						}
					}
					candidate.People = people
					topics := candidate.Topics[:0]
					for _, item := range candidate.Topics {
						item.SourceEventIDs = filter(item.SourceEventIDs)
						if len(item.SourceEventIDs) > 0 {
							topics = append(topics, item)
						}
					}
					candidate.Topics = topics
					media := candidate.Media[:0]
					for _, item := range candidate.Media {
						item.SourceEventIDs = filter(item.SourceEventIDs)
						if len(item.SourceEventIDs) > 0 {
							media = append(media, item)
						}
					}
					candidate.Media = media
					tasks := candidate.PendingTasks[:0]
					for _, item := range candidate.PendingTasks {
						item.SourceEventIDs = filter(item.SourceEventIDs)
						if len(item.SourceEventIDs) > 0 {
							tasks = append(tasks, item)
						}
					}
					candidate.PendingTasks = tasks
					if err := e.bindSummarySources(ctx, in, &candidate, scope.Messages, previous.Sources); err == nil && len(candidate.Sources) > 0 {
						parsed, validationErr = candidate, nil
					} else {
						validationErr = ErrSummarySourceInvalid
					}
				}
			}
			if validationErr != nil {
				if errors.Is(validationErr, ErrSummarySourceMissing) || errors.Is(validationErr, ErrSummarySourceInvalid) {
					// A model can keep inventing a source ID even after the
					// read-only repair call. The verified local fallback still
					// represents this batch and lets compression finish without
					// weakening provenance checks or overwriting the old summary.
					fallback := verifiedFallbackSummary(selected)
					fitFallbackSummary(&fallback)
					if bindErr := e.bindSummarySources(context.WithoutCancel(ctx), in, &fallback, selected, previous.Sources); bindErr == nil {
						parsed, validationErr = fallback, nil
					} else {
						return false, validationErr
					}
				}
				if validationErr != nil {
					return false, fmt.Errorf("%w: %s", ErrSummaryInvalid, validationErr)
				}
			}
		}
	}
	if previous.Version == 1 {
		mergeVerifiedSummaryHistory(&parsed, previous)
		if err := e.bindSummarySources(context.WithoutCancel(ctx), in, &parsed, selected, previous.Sources); err != nil {
			return false, err
		}
		canonical, err := json.Marshal(parsed)
		if err != nil {
			return false, err
		}
		result = string(canonical)
	}
	canonical, err := json.Marshal(parsed)
	if err != nil {
		return false, err
	}
	result = string(canonical)
	expected := fingerprintTurns(scope.Messages[:end])
	persistCtx := context.WithoutCancel(ctx)
	err = e.Store.scopeTransaction(scope.ID, func(data *persisted) error {
		if guard != nil && !guard() {
			return ErrCompressionPermissionRevoked
		}
		current, err := e.Store.RecallEpoch(persistCtx)
		if err != nil {
			return err
		}
		if current != epoch {
			return ErrContextChanged
		}
		s, ok := data.Scopes[scope.ID]
		if !ok || s.CompressedCount != scope.CompressedCount || len(s.Messages) < end || fingerprintTurns(s.Messages[:end]) != expected {
			return ErrContextChanged
		}
		s.Summary = result
		s.CompressedCount = end
		s.SummaryBoundary = len(scope.Messages)
		s.SummaryUpdated = time.Now().UTC()
		data.Scopes[s.ID] = s
		return nil
	})
	return err == nil, err
}

func compressionFallbackCode(code string) bool {
	switch code {
	case "model_output_token_limit", "model_response_incomplete", "model_response_too_large", "model_upstream_timeout", "model_deadline_exceeded", "model_network_timeout":
		return true
	default:
		return false
	}
}

// fitFallbackSummary keeps the source-bound local fallback within the same
// schema budget as a model-produced summary. A large batch can otherwise make
// the safe fallback fail validation and surface the original timeout again.
func fitFallbackSummary(summary *contextSummary) {
	for summaryJSONLength(*summary) > 3500 || len(summaryJSONBytes(*summary)) > 14000 {
		switch {
		case len(summary.Topics) > 1:
			summary.Topics = summary.Topics[1:]
		case len(summary.Media) > 1:
			summary.Media = summary.Media[1:]
		case len(summary.People) > 1:
			summary.People = summary.People[1:]
		case len(summary.PendingTasks) > 1:
			summary.PendingTasks = summary.PendingTasks[1:]
		case len(summary.Preferences) > 0:
			summary.Preferences = summary.Preferences[1:]
		case len(summary.Corrections) > 0:
			summary.Corrections = summary.Corrections[1:]
		default:
			for i := range summary.Topics {
				summary.Topics[i].Text = boundedText(summary.Topics[i].Text, 120)
			}
			for i := range summary.Media {
				summary.Media[i].Title = boundedText(summary.Media[i].Title, 140)
			}
			return
		}
	}
}

// verifiedFallbackSummary creates a conservative summary when both model
// attempts fail schema validation. Every claim is copied from a verified user
// event or an attached host observation and remains source-bound by
// bindSummarySources before persistence.
func verifiedFallbackSummary(selected []Turn) contextSummary {
	out := contextSummary{
		Version:      1,
		People:       []summaryPerson{},
		Topics:       []summaryTopic{},
		Media:        []summaryMedia{},
		PendingTasks: []summaryTask{},
		Preferences:  []string{},
		Corrections:  []string{},
	}
	for i := len(selected) - 1; i >= 0 && (len(out.Topics) < 20 || len(out.Media) < 20); i-- {
		turn := selected[i]
		if turn.Role != "user" || turn.EventID == "" {
			continue
		}
		at := turn.Time.UTC().Format(time.RFC3339Nano)
		if text := strings.TrimSpace(turn.Text); text != "" && len(out.Topics) < 20 {
			state := "historical"
			if turn.Source != nil && turn.Source.Integrity == "verified_import" {
				state = "verified_import"
			}
			out.Topics = append(out.Topics, summaryTopic{SourceEventIDs: []string{turn.EventID}, Text: boundedText(text, 260), State: state, At: at})
		}
		for _, media := range turn.IncomingMedia {
			if len(out.Media) >= 20 || media.ObservationState == "" {
				break
			}
			title := strings.TrimSpace(media.ObservationExcerpt)
			if title == "" {
				title = strings.TrimSpace(media.Observation)
			}
			if title == "" {
				title = "历史" + media.Kind + "消息"
			}
			out.Media = append(out.Media, summaryMedia{SourceEventIDs: []string{turn.EventID}, Title: boundedText(title, 360), URL: "", AssetID: media.AssetID, State: boundedText(media.ObservationState, 96), At: at})
		}
	}
	// The scan above is newest-first so the most recent verified facts are
	// retained under the bounded arrays; restore chronological display order.
	for i, j := 0, len(out.Topics)-1; i < j; i, j = i+1, j-1 {
		out.Topics[i], out.Topics[j] = out.Topics[j], out.Topics[i]
	}
	for i, j := 0, len(out.Media)-1; i < j; i, j = i+1, j-1 {
		out.Media[i], out.Media[j] = out.Media[j], out.Media[i]
	}
	if len(out.Topics) > 0 {
		out.CurrentFocus = out.Topics[len(out.Topics)-1].Text
	} else if len(out.Media) > 0 {
		out.CurrentFocus = out.Media[len(out.Media)-1].Title
	}
	return out
}

// mergeVerifiedSummaryHistory prevents a valid model response for a later
// batch from silently erasing earlier verified topics or media. The merged
// packet is still bounded and re-bound to the current store before saving.
func mergeVerifiedSummaryHistory(dst *contextSummary, previous contextSummary) {
	mergeTopics := func(old, current []summaryTopic) []summaryTopic {
		out := append([]summaryTopic{}, old...)
		seen := map[string]bool{}
		for _, item := range out {
			seen[strings.Join(item.SourceEventIDs, "\x00")] = true
		}
		for _, item := range current {
			key := strings.Join(item.SourceEventIDs, "\x00")
			if !seen[key] {
				out = append(out, item)
				seen[key] = true
			}
		}
		if len(out) > 20 {
			out = out[len(out)-20:]
		}
		return out
	}
	mergeMedia := func(old, current []summaryMedia) []summaryMedia {
		out := append([]summaryMedia{}, old...)
		seen := map[string]bool{}
		for _, item := range out {
			seen[strings.Join(item.SourceEventIDs, "\x00")] = true
		}
		for _, item := range current {
			key := strings.Join(item.SourceEventIDs, "\x00")
			if !seen[key] {
				out = append(out, item)
				seen[key] = true
			}
		}
		if len(out) > 20 {
			out = out[len(out)-20:]
		}
		return out
	}
	dst.Topics = mergeTopics(previous.Topics, dst.Topics)
	dst.Media = mergeMedia(previous.Media, dst.Media)
	if dst.CurrentFocus == "" {
		dst.CurrentFocus = previous.CurrentFocus
	}
	if len(dst.Preferences) == 0 {
		dst.Preferences = append([]string{}, previous.Preferences...)
	}
	if len(dst.Corrections) == 0 {
		dst.Corrections = append([]string{}, previous.Corrections...)
	}
	for summaryJSONLength(*dst) > 3500 || len(summaryJSONBytes(*dst)) > 14000 {
		if len(dst.Topics) > 8 {
			dst.Topics = dst.Topics[1:]
			continue
		}
		if len(dst.Media) > 8 {
			dst.Media = dst.Media[1:]
			continue
		}
		changed := false
		for i := range dst.Topics {
			if len(dst.Topics[i].Text) > 180 {
				dst.Topics[i].Text = boundedText(dst.Topics[i].Text, 180)
				changed = true
			}
		}
		for i := range dst.Media {
			if len(dst.Media[i].Title) > 220 {
				dst.Media[i].Title = boundedText(dst.Media[i].Title, 220)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
}

func summaryJSONBytes(summary contextSummary) []byte {
	b, _ := json.Marshal(summary)
	return b
}

func summaryJSONLength(summary contextSummary) int {
	return utf8.RuneCount(summaryJSONBytes(summary))
}

func (e *Engine) contextTurns(scope Scope, input Input) []map[string]string {
	if len(scope.Messages) == 0 && scope.Summary == "" {
		return nil
	}
	c := e.Config.ContextConfig()
	maxTokens := e.memorySettings().RecentTokens
	history := groundedHistory(scope, input)
	sort.SliceStable(history, func(i, j int) bool { return history[i].Time.Before(history[j].Time) })
	totalHistory := len(history)
	history = prioritizeContextHistory(history, input, c.RecentMessages)
	summary := scope.Summary
	if input.SourceOnlyContext {
		summary = "null"
	} else {
		// Group provenance is checked against the host snapshot before it is
		// removed from the compact model-facing summary.
		if input.IsGroup {
			summary = e.groundedSummary(input, summary)
		}
		summary = budgetSummary(summary, c.MaxInputChars/3)
	}
	if _, native := e.model.(interface {
		ChatFunctions(context.Context, string, []map[string]string, []mcptools.Tool) (string, error)
	}); !native {
		turns := []map[string]string{}
		used := 0
		usedTokens := 0
		if summary != "null" {
			epoch, _ := e.Store.DataEpoch(context.Background())
			raw, _ := json.Marshal(map[string]any{"kind": "conversation_summary", "scope": scope.ID, "data": json.RawMessage(summary), "data_epoch": epoch, "summary_fingerprint": summaryFingerprint(scope.Summary)})
			turns = append(turns, map[string]string{"role": "user", "content": string(raw)})
			used = len(turns[0]["content"])
			usedTokens = EstimateTokens(turns[0]["content"])
		}
		rows := make(map[int]map[string]string)
		priority := contextPriorityIndexes(history, input)
		for _, i := range contextSerializationOrder(history, priority) {
			t := history[i]
			if t.TraceID != "" && t.TraceID == input.TraceID && t.Role == "user" {
				continue
			}
			var payload any
			role := t.Role
			if t.DeviceObservation != nil {
				role = "user"
				payload = map[string]any{"kind": "device_tool_observation", "data": t.DeviceObservation, "at": t.Time, "sent_to_wechat": false}
			} else {
				row := e.timelineEvidenceRow(scope.ID, t, history, max(512, c.MaxInputChars/4))
				row["is_current_message_sender"] = t.Role == "user" && t.Sender == input.Sender
				if input.IsGroup {
					row["participant_relation"] = groupHistoryRelation(input, t)
				}
				if t.Role == "user" {
					row["kind"] = "history_message"
				} else {
					row["kind"] = "history_reply"
					row["action"] = "reply"
					if text, _ := row["text"].(string); text != "" {
						row["messages"] = []string{text}
					}
				}
				payload = row
			}
			b, _ := json.Marshal(payload)
			if used+len(b) > c.MaxInputChars || usedTokens+EstimateTokens(string(b)) > maxTokens {
				continue
			}
			used += len(b)
			usedTokens += EstimateTokens(string(b))
			rows[i] = map[string]string{"role": role, "content": string(b)}
		}
		for i := range history {
			if row, ok := rows[i]; ok {
				turns = append(turns, row)
			}
		}
		return turns
	}
	// One structured chronological transcript avoids pretending every old model
	// output is a fresh assistant decision, and deduplicates current-message echo.
	timelineByIndex := map[int]map[string]any{}
	size := len(summary) + 600
	usedTokens := EstimateTokens(summary) + 200
	priority := contextPriorityIndexes(history, input)
	for _, i := range contextSerializationOrder(history, priority) {
		t := history[i]
		if t.TraceID != "" && t.TraceID == input.TraceID && t.Role == "user" {
			continue
		}
		row := e.timelineEvidenceRow(scope.ID, t, history, max(512, c.MaxInputChars/4))
		row["is_current_message_sender"] = t.Role == "user" && t.Sender == input.Sender
		if input.IsGroup {
			row["participant_relation"] = groupHistoryRelation(input, t)
		}
		if t.DeviceObservation != nil {
			row["device_observation"] = t.DeviceObservation
			row["sent_to_wechat"] = false
		}
		delete(row, "scope") // carried by the enclosing conversation_context
		compactHistoryRow(row)
		b, _ := json.Marshal(row)
		if size+len(b) > c.MaxInputChars || usedTokens+EstimateTokens(string(b)) > maxTokens {
			continue
		}
		size += len(b)
		usedTokens += EstimateTokens(string(b))
		timelineByIndex[i] = row
	}
	timeline := make([]map[string]any, 0, len(timelineByIndex))
	for i := range history {
		if row, ok := timelineByIndex[i]; ok {
			timeline = append(timeline, row)
		}
	}
	b, _ := json.Marshal(map[string]any{"scope": scope.ID, "kind": "conversation_context", "summary": json.RawMessage(summary), "timeline": timeline, "omitted_messages": totalHistory - len(timeline), "ordering": "oldest_to_newest", "note": "本会话时间线按消息ID区分气泡和投递状态。assistant_statement是旧回复；text_excerpted是节选，精确内容按message_id读取。当前请求以current_message为准。"})
	return []map[string]string{{"role": "user", "content": string(b)}}
}

// prioritizeContextHistory keeps the normal recent window, plus a deliberately
// small evidence bundle for the message currently being quoted and the latest
// earlier request from this same member. Trimming before resolving those links
// made a follow-up such as "还有一个呢" unable to see a real accepted
// attachment just outside the rolling window. It operates only on
// groundedHistory output, so it cannot resurrect deleted/redacted material.
func prioritizeContextHistory(history []Turn, input Input, limit int) []Turn {
	if limit < 1 {
		limit = 1
	}
	if len(history) <= limit {
		return history
	}
	kept := make(map[int]bool, limit+8)
	for i := max(0, len(history)-limit); i < len(history); i++ {
		kept[i] = true
	}
	for i := range contextPriorityIndexes(history, input) {
		kept[i] = true
	}
	out := make([]Turn, 0, len(kept))
	for i, turn := range history {
		if kept[i] {
			out = append(out, turn)
		}
	}
	return out
}

// contextPriorityIndexes marks evidence which must be considered before newer
// unrelated chatter consumes the byte/token allowance. It is intentionally
// limited to a current quote, the latest public group reply and one previous
// same-member request with its media receipts. Output stays chronological.
func contextPriorityIndexes(history []Turn, input Input) map[int]bool {
	priority := map[int]bool{}
	if i := recentGroupReplyIndex(history, input); i >= 0 {
		priority[i] = true
	}
	anchors := []int{}
	if input.QuotedSource != nil {
		for _, i := range sourceIndexes(history, input.QuotedSource) {
			priority[i] = true
			anchors = append(anchors, i)
		}
	}
	for i := len(history) - 1; i >= 0; i-- {
		turn := history[i]
		if turn.Role != "user" || turn.Sender != input.Sender || turn.TraceID == "" || turn.TraceID == input.TraceID {
			continue
		}
		priority[i] = true
		anchors = append(anchors, i)
		break
	}
	for _, anchorIndex := range anchors {
		anchor := history[anchorIndex]
		if anchor.TraceID == "" || anchor.Sender == "" {
			continue
		}
		for i := range history {
			media := history[i].Media
			if media != nil && media.RequestTraceID == anchor.TraceID && media.RequesterID == anchor.Sender {
				priority[i] = true
			}
		}
	}
	return priority
}

// contextSerializationOrder reserves linked evidence first, in chronological
// order, so an original request is never displaced by its later receipt. The
// caller keeps selected entries in that same natural chronology.
func contextSerializationOrder(history []Turn, priority map[int]bool) []int {
	order := make([]int, 0, len(history))
	for i := range history {
		if priority[i] {
			order = append(order, i)
		}
	}
	for i := len(history) - 1; i >= 0; i-- {
		if !priority[i] {
			order = append(order, i)
		}
	}
	return order
}

func sourceIndexes(history []Turn, ref *SourceRef) []int {
	if ref == nil {
		return nil
	}
	indexes := []int{}
	if ref.EventID != "" {
		for i, turn := range history {
			if turn.EventID == ref.EventID || turn.Source != nil && turn.Source.EventID == ref.EventID {
				indexes = append(indexes, i)
			}
		}
		if len(indexes) == 1 {
			return indexes
		}
		return nil
	}
	if ref.MessageID == "" {
		return nil
	}
	for i, turn := range history {
		if sameTimelineMessage(turn, ref) {
			indexes = append(indexes, i)
		}
	}
	if len(indexes) != 1 {
		return nil
	}
	return indexes
}

// timelineEvidenceRow is the compact, factual representation used for both
// native function-calling and legacy chat contexts.  A generated attachment is
// an event in the conversation, not an assistant sentence that merely claims
// an attachment existed.  Keeping that distinction lets a later turn decide
// whether a requested delivery actually happened without special cases for a
// particular modality.
func (e *Engine) timelineEvidenceRow(scope string, turn Turn, history []Turn, budget int) map[string]any {
	row := e.turnEvidenceFields(scope, turn, budget)
	if turn.Role == "assistant" {
		row["timeline_event"] = "assistant_message"
		if turn.RequestTraceID != "" {
			row["request_message_id"] = turn.RequestTraceID
		}
		if turn.DeliveryID != "" {
			row["delivery_id"] = turn.DeliveryID
		}
		// Stored assistant turns are appended only after the sending layer has
		// accepted the text bubble. A missing durable receipt ID on legacy data
		// remains distinct from an unsent draft.
		row["delivery_receipt_state"] = "accepted"
	}
	if turn.QuotedSource != nil {
		if quoted := timelineQuotePreview(scope, history, turn.QuotedSource, min(512, max(160, budget/3))); quoted != nil {
			row["quoted_message"] = quoted
		}
	}
	if turn.Media == nil {
		return row
	}

	media := *turn.Media
	row["timeline_event"] = "assistant_attachment"
	row["attachment_delivery"] = mediaDeliveryEvidenceBudget(media, budget)
	// ObserveMedia creates this transport label to retain the attachment in the
	// durable transcript.  It is not a spoken/message bubble; its title and
	// receipt are represented by attachment_delivery instead.  Do not discard a
	// genuine caption which happens to accompany a media record.
	if turn.Text == "[媒体附件] "+media.Title {
		delete(row, "text")
		delete(row, "literal_user_text")
		row["attachment_only"] = true
	}
	return row
}

// mediaDeliveryEvidence deliberately exposes only conversation facts needed
// for a follow-up: which request produced an attachment, what it contained
// when known, and what receipt was observed.  URLs and provider transport
// fields stay out of the transcript; callers that need a source must use the
// scoped media tools.  This also avoids serializing the same MediaMemory in
// both each historical row and current_message.recent_media_focus.
func mediaDeliveryEvidence(media MediaMemory) map[string]any {
	return mediaDeliveryEvidenceBudget(media, 4096)
}

func mediaDeliveryEvidenceBudget(media MediaMemory, budget int) map[string]any {
	delivery := map[string]any{
		"attachment_key":       media.Key,
		"attachment_kind":      media.Kind,
		"title":                media.Title,
		"asset_id":             media.AssetID,
		"source_id":            media.SourceID,
		"request_message_id":   media.RequestTraceID,
		"requester_id":         media.RequesterID,
		"requester_name":       media.RequesterName,
		"task_id":              media.TaskID,
		"delivery_state":       media.State,
		"delivery_phase":       media.Phase,
		"accepted_parts":       media.AcceptedParts,
		"total_parts":          media.TotalParts,
		"receipt_reference_id": media.JobID,
	}
	if media.Reason != "" {
		delivery["delivery_reason"] = boundedText(media.Reason, 240)
	}
	if media.SynthesisTextKnown {
		// Preserve a useful script excerpt without allowing one generated asset to
		// evict its original request and nearby real bubbles from the context.
		limit := min(1200, max(160, budget/3))
		delivery["synthesis_text"] = boundedText(media.SynthesisText, limit)
		delivery["synthesis_text_state"] = "verified"
	} else {
		delivery["synthesis_text_state"] = "unknown"
	}
	switch {
	case media.State == "accepted" && (media.TotalParts == 0 || media.AcceptedParts >= media.TotalParts):
		delivery["receipt_state"] = "accepted"
	case media.AcceptedParts > 0:
		delivery["receipt_state"] = "partially_accepted"
	case media.State == "failed" || media.State == "cancelled" || media.State == "canceled":
		delivery["receipt_state"] = "not_accepted"
	default:
		delivery["receipt_state"] = "not_confirmed"
	}
	return delivery
}

func timelineQuotePreview(scope string, history []Turn, ref *SourceRef, budget int) map[string]any {
	if ref == nil {
		return nil
	}
	var chosen *Turn
	// Prefer the immutable event identity.  Message/trace IDs are adapter
	// identifiers and historic imports can legitimately reuse them, so they are
	// only a fallback when exactly one sender-compatible record exists.
	for i := range history {
		turn := &history[i]
		if ref.EventID != "" && (turn.EventID == ref.EventID || turn.Source != nil && turn.Source.EventID == ref.EventID) {
			if chosen != nil {
				return timelineUnresolvedQuote(scope, ref)
			}
			chosen = turn
		}
	}
	if chosen == nil && ref.MessageID != "" {
		for i := range history {
			turn := &history[i]
			if !sameTimelineMessage(*turn, ref) {
				continue
			}
			if chosen != nil {
				return timelineUnresolvedQuote(scope, ref)
			}
			chosen = turn
		}
	}
	if chosen != nil {
		turn := *chosen
		literal, state := literalTurn(turn)
		text, excerpted := historicalText(literal, budget)
		return map[string]any{
			"scope":              scope,
			"message_id":         turn.TraceID,
			"source_event_id":    turn.EventID,
			"source":             turn.Source,
			"sender_id":          turn.Sender,
			"sender_name":        turn.SenderName,
			"sender_name_source": turn.SenderNameSource,
			"at":                 turn.Time,
			"text":               text,
			"user_text_state":    state,
			"text_excerpted":     excerpted,
		}
	}
	return timelineUnresolvedQuote(scope, ref)
}

func timelineUnresolvedQuote(scope string, ref *SourceRef) map[string]any {
	return map[string]any{
		"scope": scope, "message_id": ref.MessageID, "source_event_id": ref.EventID,
		"source": ref, "sender_id": ref.Sender, "text_state": "not_in_visible_timeline",
	}
}

func sameTimelineMessage(turn Turn, ref *SourceRef) bool {
	if ref.MessageID == "" || ref.MessageID != turn.TraceID && (turn.Source == nil || ref.MessageID != turn.Source.MessageID) {
		return false
	}
	if ref.Sender != "" && turn.Sender != "" && ref.Sender != turn.Sender {
		return false
	}
	if turn.Source != nil {
		if ref.Account != "" && turn.Source.Account != "" && ref.Account != turn.Source.Account {
			return false
		}
		if ref.Thread != "" && turn.Source.Thread != "" && ref.Thread != turn.Source.Thread {
			return false
		}
		if ref.ServerID != "" && turn.Source.ServerID != "" && ref.ServerID != turn.Source.ServerID {
			return false
		}
	}
	return true
}

// Bound historical observations individually so one long video transcript
// cannot evict all preceding conversation. The current request is never passed
// through this helper; original memory remains intact and excerpts are marked.
func historicalText(text string, budget int) (string, bool) {
	if len(text) <= budget {
		return text, false
	}
	return boundedText(text, budget), true
}
func recentMediaFocus(scope Scope) []MediaMemory {
	items := []MediaMemory{}
	seen := map[string]bool{}
	requests := map[string]Turn{}
	uniqueByTrace := map[string]Turn{}
	for _, turn := range scope.Messages {
		if turn.Role == "user" && turn.TraceID != "" && turn.Sender != "" {
			key := mediaRequestIdentity(turn.TraceID, turn.Sender)
			// Duplicate traces are possible after historical imports. Mark an
			// ambiguous pair unusable rather than associating a media receipt
			// with whichever sender happened to be visited last.
			if old, exists := requests[key]; exists && old.EventID != turn.EventID {
				requests[key] = Turn{}
			} else if !exists {
				requests[key] = turn
			}
			if old, exists := uniqueByTrace[turn.TraceID]; exists && old.Sender != turn.Sender {
				uniqueByTrace[turn.TraceID] = Turn{}
			} else if !exists {
				uniqueByTrace[turn.TraceID] = turn
			}
		}
	}
	for i := len(scope.Messages) - 1; i >= 0 && len(items) < 6; i-- {
		m := scope.Messages[i].Media
		if m != nil && (m.State == "accepted" || m.State == "observed" || m.AcceptedParts > 0) {
			copy := *m
			if copy.RequestTraceID == "" {
				copy.RequestTraceID = scope.Messages[i].TraceID
			}
			if copy.RequestTraceID != "" && copy.RequesterID == "" {
				// Old delivery records may have no requester stamp. They are only
				// associated for display when this scope has one unambiguous sender;
				// provenance backfill itself still requires a stamped requester.
				if request := uniqueByTrace[copy.RequestTraceID]; request.Sender != "" {
					copy.RequesterID, copy.RequesterName = request.Sender, request.SenderName
				}
			}
			if copy.RequestTraceID != "" && copy.RequesterID != "" {
				if request, ok := requests[mediaRequestIdentity(copy.RequestTraceID, copy.RequesterID)]; ok && request.EventID != "" {
					if copy.RequesterName == "" {
						copy.RequesterName = request.SenderName
					}
				}
			}
			key := copy.Key
			if copy.AssetID != "" {
				key = copy.AssetID + "|" + copy.Kind + "|" + copy.RequestTraceID
			}
			if !seen[key] {
				items = append(items, contextMediaFocus(copy))
				seen[key] = true
			}
		}
	}
	return items
}

func mediaRequestIdentity(trace, requester string) string {
	return trace + "\x00" + requester
}

// contextMediaFocus is an index for deciding whether an old attachment might
// be relevant to the current request.  The detailed, chronological attachment
// record belongs in conversation_context.  Keeping this index small prevents
// long synthesized text, transport URLs and provider diagnostics from being
// duplicated in every current_message packet.
func contextMediaFocus(media MediaMemory) MediaMemory {
	return MediaMemory{
		VoiceID:        media.VoiceID,
		VoiceEngine:    media.VoiceEngine,
		VoiceProfile:   media.VoiceProfile,
		ParentAssetID:  media.ParentAssetID,
		RequestTraceID: media.RequestTraceID,
		RequesterID:    media.RequesterID,
		RequesterName:  media.RequesterName,
		TaskID:         media.TaskID,
		CachedMIME:     media.CachedMIME,
		URL:            media.URL,
		Key:            media.Key,
		Kind:           media.Kind,
		Title:          media.Title,
		SourceID:       media.SourceID,
		AssetID:        media.AssetID,
		JobID:          media.JobID,
		State:          media.State,
		Phase:          media.Phase,
		Reason:         boundedText(media.Reason, 120),
		DurationMS:     media.DurationMS,
		AcceptedParts:  media.AcceptedParts,
		TotalParts:     media.TotalParts,
		Retries:        media.Retries,
	}
}
func referencesPriorMedia(text string) bool {
	for _, s := range []string{"原视频", "原版视频", "刚才的", "刚才那个", "原音频", "原文件", "这首", "那个视频", "转发一下"} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// Compact only redundant transport scaffolding. Identity, unknown actor values,
// source versions, redaction and evidence state remain explicit.
func compactHistoryRow(row map[string]any) {
	for _, key := range []string{"source", "quoted_source", "reply_context"} {
		b, _ := json.Marshal(row[key])
		if string(b) == "null" {
			delete(row, key)
		}
	}
	for _, key := range []string{"addressees", "media_observations"} {
		b, _ := json.Marshal(row[key])
		if string(b) == "null" || string(b) == "[]" {
			delete(row, key)
		}
	}
}
