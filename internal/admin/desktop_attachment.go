package admin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

// An already eligible message can be retained without sending an attachment
// to an analyzer or opening any download during intake.
func (m *Manager) stationAttachmentIntake(msg linuxnative.Message) bool {
	if msg.Direction != "incoming" || msg.AccountID != m.native.Account() || wechatapp.IsChannelsShare(msg) {
		return false
	}
	kind, _ := wechatapp.AttachmentKind(msg)
	if kind == "" {
		return false
	}
	m.mu.Lock()
	c := m.config
	m.mu.Unlock()
	return c.linked() && c.Companion.Enabled && c.Companion.Permissions.Remember &&
		(!strings.HasSuffix(msg.ThreadID, "@chatroom") || c.Companion.Permissions.ObserveGroups) && stationMediaEnabled(c, kind)
}
func stationMediaEnabled(c Config, kind string) bool {
	switch kind {
	case "image":
		return c.Behavior.ReadImages
	case "video":
		return c.Behavior.ReadVideos
	case "file", "voice":
		return true
	}
	return false
}

type stationMediaReader interface {
	Native
	StreamVerifiedIncomingMedia(context.Context, string, string, int64, io.Writer) (linuxnative.VerifiedIncomingMedia, error)
}
type stationOriginal struct {
	m                    *Manager
	store                *companion.Store
	scope, thread, event string
	revision, index      int
	authorize            func(context.Context) error
	playableVoice        bool
}
type originalInfo struct {
	filename, kind, binding string
	media                   linuxnative.VerifiedIncomingMedia
}

var errOriginal = errors.New("无法核对当前来源的附件，请检查登录、授权、收件记录和消息版本")
var errOriginalTransfer = errors.New("未取得已核验的附件，请检查微信原件是否过期或超过原生服务的 512 MiB 上限")

func (o stationOriginal) allowed(ctx context.Context, kind string) bool {
	if ctx.Err() != nil || o.scope == "" || o.scope != o.m.desktopRoundScope() {
		return false
	}
	c := o.m.Config().Config
	return c.linked() && !c.ConnectionPaused && c.Companion.Permissions.Remember && permittedRecipient(c, o.thread) &&
		(!strings.HasSuffix(o.thread, "@chatroom") || c.Companion.Permissions.ObserveGroups) && stationMediaEnabled(c, kind)
}

// Only the event from this role store can select the native message.
// A quote, a platform row number supplied by the model or an old asset
// reference is insufficient even if the same account still has the file.
func (o stationOriginal) resolve(ctx context.Context, n stationMediaReader) (wechatapp.AttachmentSource, error) {
	var zero wechatapp.AttachmentSource
	if o.authorize(ctx) != nil || o.index < 0 || o.revision < 1 {
		return zero, errOriginal
	}
	scope := companion.ScopeID("wechat", n.Account(), o.thread)
	ev, err := o.store.ReadEvent(ctx, []string{scope}, o.event)
	if err != nil || ev.RequestScoped || ev.Role != "user" || ev.Revision != o.revision || ev.Source == nil ||
		ev.Source.InstanceID != o.store.SourceInstanceID() || ev.Source.Integrity == "conflicted" || ev.Source.ServerID == "" ||
		ev.Trace == "" || ev.Source.MessageID != ev.Trace || ev.Sender != ev.Source.Sender || o.index >= len(ev.IncomingMedia) {
		return zero, errOriginal
	}
	item := ev.IncomingMedia[o.index]
	if item.Source.MessageID != ev.Trace || item.Source.ServerID != ev.Source.ServerID || item.UploaderID != ev.Sender || !o.allowed(ctx, item.Kind) {
		return zero, errOriginal
	}
	msg, err := n.Message(ctx, ev.Trace)
	if err != nil || msg.AccountID != n.Account() || msg.ID != ev.Trace || msg.ThreadID != o.thread || msg.Direction != "incoming" || msg.IsQuotedText() || wechatapp.IsChannelsShare(msg) ||
		msg.ServerID != ev.Source.ServerID || msg.SenderID != ev.Sender || msg.Type != ev.Source.MessageType {
		return zero, errOriginal
	}
	at, e := time.Parse(time.RFC3339Nano, msg.CreatedAt)
	saved, se := time.Parse(time.RFC3339Nano, ev.Source.OccurredAt)
	kind, filename := wechatapp.AttachmentKind(msg)
	if e != nil || se != nil || !at.Equal(saved) || kind != item.Kind || filename == "" {
		return zero, errOriginal
	}
	dataset, err := n.Identity(ctx)
	if err != nil || !bot.CheckpointAttachment(ctx, o.m.currentWorkerStateDir(), dataset, o.store, msg) || !o.allowed(ctx, kind) || o.authorize(ctx) != nil {
		return zero, errOriginal
	}
	return wechatapp.AttachmentSource{Account: msg.AccountID, Dataset: dataset, Thread: msg.ThreadID, Message: msg.ID, Server: msg.ServerID, Sender: msg.SenderID, Occurred: msg.CreatedAt, BodyHash: fmt.Sprintf("%x", sha256.Sum256([]byte(msg.Body))), Kind: kind, Filename: filename}, nil
}

type originalWriter struct {
	dst     io.Writer
	allowed func() bool
}

func (w originalWriter) Write(b []byte) (int, error) {
	if !w.allowed() {
		return 0, errOriginal
	}
	return w.dst.Write(b)
}

// The native client verifies the declared rendition. Independently verify
// the staged bytes, then re-open the same source before exposing any part.
func (o stationOriginal) withOriginal(ctx context.Context, use func(*os.File, originalInfo) error) error {
	n, ok := o.m.native.(stationMediaReader)
	if !ok {
		return errOriginal
	}
	before, err := o.resolve(ctx, n)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "wechat-original-*")
	if err != nil {
		return errOriginalTransfer
	}
	defer os.Remove(f.Name())
	defer f.Close()
	hash := sha256.New()
	// Avoid rebuilding the contact list and the entire account configuration
	// for every buffer. Full source proofs run on both sides of the transfer.
	writer := originalWriter{io.MultiWriter(f, hash), func() bool {
		if ctx.Err() != nil {
			return false
		}
		o.m.mu.Lock()
		defer o.m.mu.Unlock()
		c := o.m.config
		return c.linked() && !c.ConnectionPaused && c.Companion.Permissions.Remember && permittedRecipient(c, o.thread) &&
			(!strings.HasSuffix(o.thread, "@chatroom") || c.Companion.Permissions.ObserveGroups) &&
			stationMediaEnabled(c, before.Kind) && o.scope == o.m.desktopRoundScopeLocked()
	}}
	var media linuxnative.VerifiedIncomingMedia
	if o.playableVoice && before.Kind == "voice" {
		voice, ok := n.(interface {
			StreamVerifiedPlayableVoice(context.Context, string, int64, io.Writer) (linuxnative.VerifiedIncomingMedia, error)
		})
		if !ok {
			return errOriginalTransfer
		}
		media, err = voice.StreamVerifiedPlayableVoice(ctx, before.Message, 512<<20, writer)
	} else {
		media, err = n.StreamVerifiedIncomingMedia(ctx, before.Message, before.Kind, 512<<20, writer)
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errOriginal) {
			return errOriginal
		}
		return errOriginalTransfer
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil || size != media.Bytes || size <= 0 || fmt.Sprintf("%x", hash.Sum(nil)) != media.SHA256 {
		return errOriginalTransfer
	}
	after, err := o.resolve(ctx, n)
	if err != nil || before != after {
		return errOriginal
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return errOriginalTransfer
	}
	return use(f, originalInfo{filename: before.Filename, kind: before.Kind, media: media, binding: before.AssetID()})
}
