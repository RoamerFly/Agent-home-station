package companion

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var continuationRequest = regexp.MustCompile(`^(再|麻烦|请)?(补充|补看|补读|补|续上|接着|继续|展开|详细说|说详细|说下去|讲下去|还有|然后|后面|接下来)(看|读|说|讲|总结|说说|讲讲|一下|一点|一点儿|下|后面|剩下的|呢|吗|吧|呀|啊|嘛|哈|可以吗|好吗)*$`)
var observedVideoDuration = regexp.MustCompile(`(?:^|; )video ([0-9]+(?:\.[0-9]+)?)s(?:;|$)`)
var observedTranscriptRange = regexp.MustCompile(`(?:^|; )transcript ([0-9]+(?:\.[0-9]+)?)-([0-9]+(?:\.[0-9]+)?)s(?:;|$)`)

type conversationContinuation struct {
	ReplyText       string             `json:"accepted_reply_excerpt"`
	ReplyEvent      string             `json:"accepted_reply_event_id,omitempty"`
	ReplyAt         time.Time          `json:"accepted_reply_at"`
	MessagesSince   int                `json:"intervening_messages"`
	OriginalRequest string             `json:"original_message_id,omitempty"`
	Video           *videoContinuation `json:"video,omitempty"`
}

type videoContinuation struct {
	ObservedRange string  `json:"observed_range"`
	AudioStart    float64 `json:"next_audio_start_seconds"`
	Duration      float64 `json:"duration_seconds"`
}

func isShortContinuation(text string) bool {
	text = strings.TrimFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	return continuationRequest.MatchString(text)
}

func hasVideoContinuation(turns []map[string]string) bool {
	for i := len(turns) - 1; i >= 0; i-- {
		var packet struct {
			Kind         string                    `json:"kind"`
			Continuation *conversationContinuation `json:"conversation_continuation"`
		}
		if json.Unmarshal([]byte(turns[i]["content"]), &packet) == nil && packet.Kind == "current_message" {
			return packet.Continuation != nil && packet.Continuation.OriginalRequest != "" && packet.Continuation.Video != nil
		}
	}
	return false
}

func (e *Engine) conversationContinuation(ctx context.Context, scope Scope, in Input) *conversationContinuation {
	// Quotes and new source material already have precise evidence. Historical
	// review, replay isolation and background jobs must keep their own anchor.
	if in.Channel != "wechat" || in.Preview || in.SourceOnlyContext || in.HistoricalReview || freshRoundIsolation(in) ||
		runtimeInput(in) || in.QuotedSource != nil || len(in.IncomingMedia) != 0 || in.Source == nil ||
		in.Source.MessageType != 1 || in.Source.Account != in.Account || in.Source.Thread != in.Thread || in.Source.Sender != in.Sender {
		return nil
	}
	literal, _ := literalInput(in)
	at, err := time.Parse(time.RFC3339Nano, in.MessageTime)
	if err != nil || !isShortContinuation(literal) {
		return nil
	}
	// Check native context for newer turns absent from retained memory. Unlike
	// a timeout measured from generation, this also works after a quiet night.
	reply, intervening := precedingPublicReply(scope.Messages, in, at)
	if reply == nil {
		return nil
	}
	if in.IsGroup {
		for _, row := range append(append([]ConversationEvent(nil), in.UnreadMessages...), in.GroupTimeline...) {
			stamp, err := time.Parse(time.RFC3339Nano, row.At)
			if err != nil || !stamp.After(reply.Time) || stamp.After(at) || row.MessageID == in.TraceID {
				continue
			}
			// The native bubble may be recorded just after the accepted receipt.
			// Its exact text is already represented by that reply.
			if row.NativeWindow && row.Direction == "outgoing" && stamp.Sub(reply.Time) <= 15*time.Second &&
				strings.TrimSpace(row.Text) == strings.TrimSpace(reply.Text) {
				continue
			}
			if row.Direction == "outgoing" || row.Sender == in.Sender || mediaSourceType(row.Source) {
				return nil
			}
		}
	}
	result := &conversationContinuation{
		ReplyText: budgetTokenText(reply.Text, 380), ReplyAt: reply.Time, ReplyEvent: reply.EventID, MessagesSince: intervening,
	}
	// Recover a single exact origin from accepted-delivery lineage. Never infer
	// the uploader from the nearest person in the group or reuse a typed label.
	if reply.RequestTraceID != "" {
		var origin *Turn
		for i := range scope.Messages {
			row := &scope.Messages[i]
			if row.Role == "user" && row.TraceID == reply.RequestTraceID && !row.Time.After(reply.Time) {
				if origin != nil {
					return result
				}
				origin = row
			}
		}
		if origin != nil {
			row := e.evidenceTurn(ctx, scope.ID, *origin)
			ref := row.Source
			if ref != nil && ref.MessageID == row.TraceID && ref.EventID == row.EventID && ref.EventID != "" &&
				ref.Account == in.Account && ref.Thread == in.Thread && ref.Sender == row.Sender {
				result.OriginalRequest = ref.MessageID
				result.Video = unfinishedVideo(row)
			}
		}
	}
	return result
}

func precedingPublicReply(history []Turn, in Input, at time.Time) (*Turn, int) {
	var latest *Turn
	for i := range history {
		row := &history[i]
		if row.Role != "assistant" || row.TraceID == in.TraceID || row.Time.After(at) {
			continue
		}
		if latest == nil || !row.Time.Before(latest.Time) {
			latest = row
		}
	}
	if latest == nil || at.Sub(latest.Time) > 24*time.Hour || latest.DeliveryID == "" ||
		latest.RequestScoped || latest.DeviceObservation != nil || latest.Media != nil ||
		len(latest.IncomingMedia) != 0 || maskedTurn(*latest) || strings.TrimSpace(latest.Text) == "" {
		return nil, 0
	}
	intervening := 0
	for _, row := range history {
		if row.Role != "user" || row.TraceID == in.TraceID || !row.Time.After(latest.Time) || row.Time.After(at) {
			continue
		}
		intervening++
		if len(row.IncomingMedia) != 0 || row.Sender == in.Sender || intervening > 3 {
			return nil, 0
		}
	}
	return latest, intervening
}

func unfinishedVideo(origin Turn) *videoContinuation {
	if len(origin.IncomingMedia) != 1 {
		return nil
	}
	media := origin.IncomingMedia[0]
	if media.Source.MessageID != origin.TraceID || !HasFirsthandObservation(media.ObservationParts) ||
		(media.Kind != "share" && media.Kind != "video") {
		return nil
	}
	length := observedVideoDuration.FindStringSubmatch(media.ObservedRange)
	audio := observedTranscriptRange.FindStringSubmatch(media.ObservedRange)
	if length == nil || audio == nil {
		return nil
	}
	duration, _ := strconv.ParseFloat(length[1], 64)
	next, _ := strconv.ParseFloat(audio[2], 64)
	if next <= 0 || next >= duration-0.1 {
		return nil
	}
	return &videoContinuation{ObservedRange: media.ObservedRange, AudioStart: next, Duration: duration}
}
