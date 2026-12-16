package bot

import (
	"context"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

func TestMediaAttemptChecksBeforeEveryNativeWrite(t *testing.T) {
	for _, action := range []string{"submit", "retry", "reconcile"} {
		t.Run(action, func(t *testing.T) {
			w, n, c, in := mediaWorker(t)
			calls := 0
			w.config.AuthorizeMediaAttempt = func(ctx context.Context, s MediaSeed) bool {
				calls++
				if ctx.Err() != nil || s.Input.TraceID != in.TraceID || s.SourceID != "source" || s.Media.AssetID != "asset-song-example" || s.Media.Kind != "voice" || s.Input.Sender != in.Sender {
					t.Fatal("wrong source or actor")
				}
				return action != "submit" && calls == 1
			}
			w.queueMedia(t.Context(), c, in, companion.GeneratedMedia{ID: "alias", SourceID: "source", Kind: "voice", AssetID: "asset-song-example"})
			d := w.runtime.Media[0]
			if action == "submit" {
				if n.sends != 0 || calls != 1 || d.State != "stopped" {
					t.Fatal(n.sends, calls, d.State)
				}
				return
			}
			if n.sends != 1 || calls != 1 {
				t.Fatal(n.sends, calls)
			}
			w.runtime.SendGates = nil
			d.Next = time.Time{}
			if action == "retry" {
				n.status.State, n.status.Retryable = "failed", true
				d.State, d.Checks = "retry_wait", 1
			} else {
				w.sender = &recoveringMediaNative{n}
				n.status.State = "needs_review"
				d.State, d.Checks = "waiting", 2
				n.status.VoiceChunks = []linuxnative.VoiceChunkStatus{{Index: 0, State: "accepted", ServerID: "123", HasReceipt: true}, {Index: 1, State: "needs_review"}}
			}
			w.reconcileMedia(t.Context())
			if calls != 2 || n.retries != 0 || n.sends != 1 {
				t.Fatal(calls, n.retries, n.sends, d.State)
			}
			if action == "reconcile" {
				if d.State != "checking_receipt" {
					t.Fatal(d.State)
				}
				n.status.State, n.status.ServerID = "accepted", "receipt"
				n.status.VoiceChunks[1] = linuxnative.VoiceChunkStatus{Index: 1, State: "accepted", ServerID: "124", HasReceipt: true}
				d.Next = time.Time{}
				w.reconcileMedia(t.Context())
				if calls != 2 || n.retries != 0 || d.State != "accepted" {
					t.Fatal("late receipt lost", calls, n.retries, d.State)
				}
			} else if d.State != "stopped" || d.Retries != 0 {
				t.Fatal("unattempted retry counted", d.State, d.Retries)
			}
		})
	}
}

func TestMediaAttemptRevokedDuringResumeCheckpoint(t *testing.T) {
	w, n, in, old := resumeFixture(t)
	calls := 0
	w.config.AuthorizeMediaAttempt = func(_ context.Context, s MediaSeed) bool {
		calls++
		if s.SourceID != old.SourceID || s.Input.TraceID != old.Trace || s.Trace != in.TraceID {
			t.Fatal("unbound continuation")
		}
		return false
	}
	_, reason := w.resumeMissingMedia(t.Context(), in, old)
	if reason != "media_resume_missing_not_authorized" || calls != 1 || n.resumes != 0 || !old.Status.VoiceChunks[0].HasReceipt {
		t.Fatal(reason, calls, n.resumes)
	}
}

func TestMediaAttemptUncachedQueueRestart(t *testing.T) {
	w, n, c, in := mediaWorker(t)
	c.Config.Permissions.Remember = false
	msg := fixtureMessage("ephemeral", in.Thread, "synthetic voice request", "incoming")
	msg.AccountID, msg.SenderID, msg.ServerID = in.Account, in.Sender, "synthetic-server"
	w.source = &fakeSource{messages: map[string]linuxnative.Message{msg.ID: msg}}
	source := messageSource(msg)
	in.Source, in.TraceID, in.MessageTime, in.Text, in.OriginalText, in.ReplyContext = &source, msg.ID, msg.CreatedAt, msg.Body, &msg.Body, nil
	w.config.Draining = func() bool { return true }
	w.queueMedia(t.Context(), c, in, companion.GeneratedMedia{ID: "original-source", Kind: "voice", RequiresSourceProof: true})
	if n.sends != 0 || len(w.runtime.Media) != 1 {
		t.Fatal("not staged")
	}
	if err := w.loadRuntime("server-1"); err != nil {
		t.Fatal(err)
	}
	d := w.runtime.Media[0]
	if !d.RequiresSourceProof || w.mediaAttemptAllowed(t.Context(), d) {
		t.Fatal("lost private marker or defaulted to public")
	}
	w.config.Draining = nil
	attempts := 0
	w.config.AuthorizeMediaAttempt = func(ctx context.Context, seed MediaSeed) bool {
		attempts++
		return seed.Media.RequiresSourceProof && seed.Input.TraceID == msg.ID && seed.Input.Sender == in.Sender && seed.SourceID == "original-source"
	}
	d.Next = time.Time{}
	w.reconcileMedia(t.Context())
	if n.sends != 1 || attempts != 1 {
		t.Fatal(n.sends, attempts, d.State, d.Reason)
	}
}
