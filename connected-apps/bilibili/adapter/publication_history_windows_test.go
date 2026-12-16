package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/workbench/bilicoord"
)

func TestPublicationHistoryInterruptedUploadAndLateReceipt(t *testing.T) {
	base := t.TempDir()
	configure := func(f *biliPublicationFixture) {
		f.publisher = f.publisher.RequireOwnerReview().WithPublicationHistory(ID, bilicoord.PublicationLocker(base))
	}
	submit := func(f *biliPublicationFixture, id string) apphost.PublicationView {
		r, err := f.publisher.ReviewForOwner(t.Context(), f.actor, ID, id)
		if err != nil || r.Prior != nil {
			t.Fatalf("unexpected prior: %v %v", r.Prior, err)
		}
		result, err := f.publisher.ApproveAndSubmit(t.Context(), f.actor, apphost.PublicationApproval{AppID: ID, JobID: id, Manifest: r.Task.ManifestSHA256, Revision: r.Revision, ConnectionID: f.draft.Target.ConnectionID, Title: f.draft.Title, Body: f.draft.Body, Options: f.draft.Options})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	a := verifiedReconciliationFixture(t)
	configure(a)
	a.provider.failPart = true
	id := a.save()
	if v := submit(a, id); v.State != "awaiting_receipt" || a.provider.posts != 0 {
		t.Fatal(v)
	}
	if n, e := a.publisher.SharePublicationHistory(t.Context(), a.actor, ID); n != 0 || e != nil {
		t.Fatalf("upload treated as post %d %v", n, e)
	}
	b := verifiedReconciliationFixture(t)
	configure(b)
	b.provider.failPost = true
	if v := submit(b, b.save()); v.State != "awaiting_receipt" || b.provider.posts != 1 {
		t.Fatal(v)
	}
	a.restart()
	configure(a)
	a.provider.failPart = false
	if _, e := a.publisher.Action(t.Context(), a.actor, id, "resume"); !errors.Is(e, apphost.ErrPublicationRepeat) || a.provider.posts != 0 || len(a.provider.parts) != 2 {
		t.Fatalf("stale resume: %v", e)
	}
	// Seed an empty user profile from a legacy targeted submission, including
	// the lost-response checkpoint. This must never trigger provider traffic.
	other := t.TempDir()
	b.publisher = b.publisher.WithPublicationHistory(ID, bilicoord.PublicationLocker(other))
	if n, e := b.publisher.SharePublicationHistory(t.Context(), b.actor, ID); n != 1 || e != nil || b.provider.queries != 0 {
		t.Fatalf("history %d %v", n, e)
	}
	b.actor.RequestKey = "new-draft"
	r, e := b.publisher.ReviewForOwner(t.Context(), b.actor, ID, b.save())
	if e != nil || r.Prior == nil || r.Prior.Accepted {
		t.Fatalf("unknown receipt: %v %v", r.Prior, e)
	}
}

func TestPublicationHistoryIsolationAndCorruption(t *testing.T) {
	base := t.TempDir()
	lock := bilicoord.PublicationLocker(base)
	identity, digest, other := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)
	l, e := lock(identity, digest)
	if e != nil {
		t.Fatal(e)
	}
	if e = l.Record(false); e != nil {
		t.Fatal(e)
	}
	l.Close()
	for _, key := range [][2]string{{other, digest}, {identity, other}} {
		separate, e := lock(key[0], key[1])
		if e != nil || separate.Match().Version != "" {
			t.Fatalf("crossed account or content: %v", e)
		}
		separate.Close()
	}
	files, e := filepath.Glob(filepath.Join(base, "AgentHome", "Workbenches", "bilibili", "PublicationHistory", "*.bin"))
	if e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
	if e = os.WriteFile(files[0], []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	if l, e := lock(identity, digest); e == nil {
		l.Close()
		t.Fatal("corrupt history allowed a fresh post")
	}
}
