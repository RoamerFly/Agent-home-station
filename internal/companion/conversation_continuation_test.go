package companion

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/mcptools"
)

type continuationModel struct {
	current     string
	system      string
	reader      bool
	receiptSeen bool
}

func (*continuationModel) Chat(context.Context, string, []map[string]string) (string, error) {
	panic("native tool path required")
}

func (m *continuationModel) ChatFunctions(_ context.Context, system string, turns []map[string]string, tools []mcptools.Tool) (string, error) {
	for _, turn := range turns {
		if strings.Contains(turn["content"], "synthetic_tail_evidence") {
			m.receiptSeen = true
			return `{"action":"reply","messages":["已续读合成视频尾段。"]}`, nil
		}
		if strings.Contains(turn["content"], `"kind":"current_message"`) {
			m.current = turn["content"]
		}
	}
	m.system = system
	for _, tool := range tools {
		m.reader = m.reader || tool.Name == "video_inspect"
	}
	var packet struct {
		Continuation *conversationContinuation `json:"conversation_continuation"`
	}
	if json.Unmarshal([]byte(m.current), &packet) == nil && packet.Continuation != nil && packet.Continuation.Video != nil && m.reader {
		args := map[string]any{"action": "audio", "message_id": packet.Continuation.OriginalRequest, "start_seconds": packet.Continuation.Video.AudioStart}
		result, _ := json.Marshal(map[string]any{"action": "tool", "tool": "video_inspect", "arguments": args})
		return string(result), nil
	}
	return `{"action":"reply","messages":["请确认所指内容。"]}`, nil
}

type continuationReader struct {
	pregrantVideoAccess
	name string
	args json.RawMessage
}

func (r *continuationReader) Call(_ context.Context, name string, args json.RawMessage) (string, error) {
	r.name, r.args = name, args
	return `{"transcript":"synthetic_tail_evidence","complete":true}`, nil
}

func TestOvernightGroupContinuationUsesAcceptedReplyAndOriginalVideo(t *testing.T) {
	c := enabledConfig()
	c.Permissions.Remember = true
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Now().Add(-11 * time.Hour).Truncate(time.Second)
	source := syntheticNativeInput(Input{Channel: "wechat", Account: "a", Thread: "room@chatroom", Sender: "uploader", Text: "", IsGroup: true, Mode: "direct"}, "original-share")
	source.MessageTime = base.Format(time.RFC3339Nano)
	source.Source.OccurredAt = source.MessageTime
	source.Source.MessageType = 49
	source.IncomingMedia = []IncomingMediaRef{{Kind: "share", Source: *source.Source, UploaderID: source.Sender}}
	if err := s.Observe(source, c, base); err != nil {
		t.Fatal(err)
	}
	ref, ok := s.SourceForInput(source)
	if !ok {
		t.Fatal("no retained source")
	}
	if err := s.CacheIncomingObservationWithCoverage("wechat", *ref, "合成前段", "video 470.875s; sampled frames=6; transcript 0-179.910s", "合成前段",
		ObservationPart{Kind: ObservationAudioTranscript, Range: "视频音轨 0–179.910秒", Excerpt: "合成前段"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptedDelivery(source, "这段只读了前三分钟，后面可以接着讲。", "native:synthetic-accepted", c, base.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	current := syntheticNativeInput(Input{Channel: "wechat", Account: "a", Thread: source.Thread, Sender: "another-member", Text: "补一下", IsGroup: true, Directed: true, Mode: "direct", MentionContext: "native window not available"}, "followup")
	current.MessageTime = base.Add(10*time.Hour + 44*time.Minute).Format(time.RFC3339Nano)
	current.Source.OccurredAt = current.MessageTime
	model := &continuationModel{}
	reader := &continuationReader{}
	e, err := New(c, s, model, "policy")
	if err != nil {
		t.Fatal(err)
	}
	e.Tools = reader
	e.MaxToolCalls = 4
	d, err := e.Respond(t.Context(), current)
	if err != nil || !model.reader || !model.receiptSeen || reader.name != "video_inspect" ||
		!strings.Contains(string(reader.args), `"start_seconds":179.91`) ||
		!strings.Contains(string(reader.args), `"message_id":"original-share"`) ||
		!strings.Contains(model.current, "后面可以接着讲") || len(d.Messages) != 1 {
		t.Fatalf("decision=%+v error=%v tool=%s args=%s current=%s", d, err, reader.name, reader.args, model.current)
	}
	scope := s.Context(current, c, time.Now())
	current.QuotedSource = &SourceRef{MessageID: "explicit-different-message"}
	if e.conversationContinuation(t.Context(), scope, current) != nil {
		t.Fatal("heuristic replaced an explicit quotation")
	}
	current.QuotedSource = nil
	current.Thread = "other@chatroom"
	if e.conversationContinuation(t.Context(), s.Context(current, c, time.Now()), current) != nil {
		t.Fatal("continuation crossed conversation")
	}
	current.Thread = source.Thread
	scope.Messages = append(scope.Messages, Turn{Role: "user", Sender: current.Sender, TraceID: "intervening", Text: "另一个话题", Time: base.Add(9 * time.Hour)})
	if e.conversationContinuation(t.Context(), scope, current) != nil {
		t.Fatal("continuation ignored a newer topic from the requester")
	}
}
