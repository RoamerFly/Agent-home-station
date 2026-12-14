package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

// Only this encrypted record holds the native upload handle. An upload
// represents an immutable input and is never a delivery receipt.
type scheduledAttachment struct {
	Thread, Event, Binding, Upload, Kind, Name, Hash, Variant string
	Revision, Index, AcceptedParts, TotalParts                int
	Bytes                                                     int64
}
type forwardSelection struct {
	Event     string `json:"event_id"`
	Thread    string `json:"source_thread_id"`
	Revision  int    `json:"expected_revision"`
	Index     *int   `json:"media_index"`
	Target    string `json:"target_thread_id"`
	Key       string `json:"request_key"`
	RunAt     string `json:"run_at"`
	Delay     *int64 `json:"delay_seconds"`
	Immediate bool   `json:"immediate"`
}

type stationUploader interface {
	UploadVerified(context.Context, string, string, io.Reader, int64, string) (linuxnative.UploadSource, error)
}

func canSendScheduled(c Config, kind string) bool {
	if kind == "text" {
		return c.Companion.Permissions.ReplyText
	}
	return toolsLimit(kind) > 0 && companion.MediaPermitted(c.Companion.Permissions, kind)
}

func (s *stationSchedule) validateAttachment(ctx context.Context, store *companion.Store, t scheduledText) error {
	a := t.Attachment
	n, ok := s.m.native.(stationMediaReader)
	if !ok || store == nil || a == nil || a.Upload == "" || a.Binding == "" || a.Bytes <= 0 || len(a.Hash) != 64 {
		return errOriginal
	}
	o := stationOriginal{m: s.m, store: store, scope: s.scope, thread: a.Thread, event: a.Event, revision: a.Revision, index: a.Index,
		authorize: func(ctx context.Context) error {
			if !s.current() || s.m.checkWechatSubmission(ctx) != nil {
				return errScheduleAccess
			}
			return nil
		}}
	if ok, e := s.m.authorizeConversation(ctx, a.Thread); e != nil || !ok {
		return errScheduleAccess
	}
	source, err := o.resolve(ctx, n)
	if err != nil || source.Kind != a.Kind || source.AssetID() != a.Binding {
		return errOriginal
	}
	return s.liveKind(ctx, t.Reminder.Target, a.Kind)
}

func (s *stationSchedule) forward(ctx context.Context, store *companion.Store, r forwardSelection, origin *scheduledOrigin) (scheduledText, error) {
	var empty scheduledText
	if !s.current() || store == nil || r.Event == "" || r.Revision < 1 || r.Index == nil || *r.Index < 0 || r.Thread == "" || r.Target == "" || strings.TrimSpace(r.Key) == "" {
		return empty, errOriginal
	}
	if r.Immediate && (r.Delay != nil || r.RunAt != "") {
		return empty, errors.New("请在立即转发和定时转发中选择一项")
	}
	actor := "console"
	if origin != nil {
		actor = agentID(origin.Thread, origin.Sender, origin.Trace, origin.Event)
	}
	id := "linked-f-" + agentID(s.scope, s.account, actor, r.Key)
	data, _ := json.Marshal(r)
	fp := agentID(string(data))
	prior := func(q scheduledQueue) (scheduledText, bool, error) {
		old, ok := q.Items[id]
		if ok && (old.Fingerprint != fp || old.State == "deleted") {
			return empty, true, errScheduleChanged
		}
		return old, ok, nil
	}
	s.m.remindersMu.Lock()
	q, err := s.load()
	s.m.remindersMu.Unlock()
	if err != nil {
		return empty, err
	}
	if old, exists, e := prior(q); exists {
		return old, e
	}
	var due time.Time
	if !r.Immediate {
		due, err = reminderDue(r.RunAt, r.Delay)
		if err != nil {
			return empty, err
		}
	}
	uploader, ok := s.m.native.(stationUploader)
	if !ok {
		return empty, errors.New("当前微信服务不支持校验附件上传")
	}
	t := scheduledText{ID: id, Title: "附件转发", State: "waiting", Fingerprint: fp, Origin: origin, Reminder: reminderSpec{Kind: "forward", Target: r.Target}}
	ev, e := store.ReadEvent(ctx, []string{companion.ScopeID("wechat", s.account, r.Thread)}, r.Event)
	if e != nil || *r.Index >= len(ev.IncomingMedia) || ev.Revision != r.Revision {
		return empty, errOriginal
	}
	kind := ev.IncomingMedia[*r.Index].Kind
	if toolsLimit(kind) == 0 {
		return empty, errOriginal
	}
	authorize := func(ctx context.Context) error {
		if s.liveKind(ctx, r.Target, kind) != nil || s.checkOrigin(ctx, store, t) != nil {
			return errScheduleAccess
		}
		if allowed, e := s.m.authorizeConversation(ctx, r.Thread); e != nil || !allowed {
			return errScheduleAccess
		}
		return nil
	}
	o := stationOriginal{m: s.m, store: store, scope: s.scope, thread: r.Thread, event: r.Event, revision: r.Revision, index: *r.Index, authorize: authorize, playableVoice: kind == "voice"}
	err = o.withOriginal(ctx, func(f *os.File, info originalInfo) error {
		media := info.media
		if info.kind != kind || media.Bytes > toolsLimit(kind) {
			return errors.New("附件超过微信当前类型的发送限制")
		}
		if len(info.filename) > 256 {
			return errors.New("文件名超过微信上传接口的 256 字节上限")
		}
		name := info.filename
		if kind == "voice" {
			typ, _, _ := strings.Cut(strings.ToLower(media.MIME), ";")
			ext := map[string]string{"audio/wav": "wav", "audio/x-wav": "wav", "audio/ogg": "ogg", "audio/mpeg": "mp3", "audio/mp4": "m4a", "audio/aac": "aac", "audio/opus": "opus"}[strings.TrimSpace(typ)]
			if ext == "" {
				return errors.New("无法核对语音的可播放格式，未转发")
			}
			name = "voice." + ext
		}
		upload, e := uploader.UploadVerified(ctx, name, media.MIME, f, media.Bytes, media.SHA256)
		if e != nil || upload.ID == "" || upload.Filename != name || upload.ByteLength != media.Bytes {
			return errors.New("微信未确认附件暂存，未创建发送任务")
		}
		t.Attachment = &scheduledAttachment{Thread: r.Thread, Event: r.Event, Revision: r.Revision, Index: *r.Index, Binding: info.binding, Upload: upload.ID, Kind: kind, Name: name, Bytes: media.Bytes, Hash: media.SHA256, Variant: media.Variant}
		return nil
	})
	if err != nil {
		return empty, err
	}
	if s.validateAttachment(ctx, store, t) != nil || s.checkOrigin(ctx, store, t) != nil {
		return empty, errOriginal
	}
	s.m.remindersMu.Lock()
	defer s.m.remindersMu.Unlock()
	q, err = s.load()
	if err != nil {
		return empty, err
	}
	if old, exists, e := prior(q); exists {
		return old, e
	}
	now := time.Now().UTC()
	if r.Immediate {
		due = now
	} else if !due.After(now) {
		return empty, errors.New("暂存期间已超过定时时间，请重新选择时间")
	}
	t.Next, t.Reminder.Due, t.Updated = due.UTC(), due.UTC(), now
	t.LastResult = "附件已暂存，等待提交"
	if err = s.save(q, t); err != nil {
		return empty, err
	}
	s.m.wakeReminderSchedule()
	return t, nil
}

func (s *Server) forwardStationAttachment(w http.ResponseWriter, r *http.Request) {
	m := s.manager
	view := m.roleMemory(r.Context())
	queue := m.stationSchedule()
	if !view.linked || queue == nil || queue.scope != view.token {
		fail(w, 409, errScheduleChanged.Error())
		return
	}
	sc, err := m.roleScope(r.Context(), r.PathValue("scope"))
	if err != nil {
		fail(w, 404, "会话不存在")
		return
	}
	var in forwardSelection
	if !decode(w, r, &in) {
		return
	}
	in.Thread, in.Event = sc.Thread, r.PathValue("id")
	item, err := queue.forward(r.Context(), view.store, in, nil)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	respond(w, 200, item.public())
}

func matchesScheduledReceipt(send linuxnative.ToolSend, status linuxnative.ToolStatus) bool {
	if send.Kind == "text" {
		return status.Kind == "" || status.Kind == "text"
	}
	return send.SourceID != "" && status.SourceID == send.SourceID && status.Kind == send.Kind
}
func scheduledVoiceReceipt(a *scheduledAttachment, status linuxnative.ToolStatus) linuxnative.ToolStatus {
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
