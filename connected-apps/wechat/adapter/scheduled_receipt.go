package adapter

import "wechat-bot/internal/linuxnative"

// ScheduledAttachment identifies an upload and its original message.
// Preserve field names for encrypted queues created by previous versions.
type ScheduledAttachment struct {
	Thread, Event, Binding, Upload, Kind, Name, Hash, Variant string
	Revision, Index, AcceptedParts, TotalParts                int
	Bytes                                                     int64
}

func MatchesScheduledReceipt(send linuxnative.ToolSend, status linuxnative.ToolStatus) bool {
	if send.Kind == "text" {
		return status.SourceID == "" && (status.Kind == "" || status.Kind == "text")
	}
	return send.SourceID != "" && status.SourceID == send.SourceID && status.Kind == send.Kind
}
func (a *ScheduledAttachment) VoiceReceipt(status linuxnative.ToolStatus) linuxnative.ToolStatus {
	if len(status.VoiceChunks) == 0 && !status.VoicePartsIncomplete {
		if a.TotalParts > 0 {
			status.State = "partial"
		}
		return status
	}
	a.TotalParts = max(a.TotalParts, len(status.VoiceChunks))
	if status.VoicePartsIncomplete {
		a.TotalParts = max(a.TotalParts, len(status.VoiceChunks)+1)
	}
	accepted := map[int]bool{}
	for _, part := range status.VoiceChunks {
		if part.State == "accepted" && part.ServerID != "" && part.HasReceipt {
			accepted[part.Index] = true
		}
	}
	a.AcceptedParts = len(accepted)
	// Native segments are consecutive, with either zero- or one-based indices.
	first := 0
	if !accepted[0] {
		first = 1
	}
	contiguous := true
	for i := 0; i < a.TotalParts; i++ {
		if !accepted[first+i] {
			contiguous = false
			break
		}
	}
	if status.VoicePartsIncomplete || !contiguous || a.AcceptedParts != a.TotalParts {
		if status.State == "accepted" || a.AcceptedParts > 0 {
			status.State = "partial"
		}
		return status
	}
	return status.WithVoiceReceipts()
}
