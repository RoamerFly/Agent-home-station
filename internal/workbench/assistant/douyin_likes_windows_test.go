package assistant

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"wechat-bot/internal/workbench/reviewdata"
)

type dyLikeFixture struct {
	dyTestDesktop
	revoked atomic.Bool
}

func (d *dyLikeFixture) CanLike(owner, login string) bool {
	return owner == "owner" && login == "session" && !d.revoked.Load()
}
func (d *dyLikeFixture) LikeReview(ctx context.Context, owner, login, work string) (reviewdata.ReviewSet, map[string]int, error) {
	if !d.CanLike(owner, login) {
		return reviewdata.ReviewSet{}, nil, errConflict
	}
	return d.set, map[string]int{"self": 1}, nil
}
func (d *dyLikeFixture) SubmitReviewedLike(ctx context.Context, owner, login, work string, t reviewdata.ReviewTarget, before func(context.Context) error) (string, error) {
	state, _, err := d.submit(ctx, before)
	return state, err
}

func TestDouyinBatchLikeGuard(t *testing.T) {
	for _, mode := range []string{"cancel", "account", "partial", "filter", "restored", "changed", "complete", "restart"} {
		t.Run(mode, func(t *testing.T) {
			lib := &dyLikeFixture{}
			lib.set = reviewdata.ReviewSet{Snapshot: "initial", Targets: map[string]reviewdata.ReviewTarget{}}
			for _, id := range []string{"1", "2", "3", "4"} {
				item := reviewdata.ReviewTarget{ID: id, Root: "1", Text: "comment"}
				lib.set.Items = append(lib.set.Items, item)
				lib.set.Targets[id] = item
			}
			st := New(t.TempDir(), "douyin")
			svc := dyService{&reviewer{st, lib, t.Context()}, lib}
			q := reviewRequest{Login: "session", Account: "owner", Work: "11"}
			if mode == "restart" {
				_, err := svc.ledger(q, func(b *dyLedger) error {
					b.Rounds = []dyDelivery{{Operation: "like", State: "running", Items: []dyDeliveryRow{{State: "liked"}, {State: "submitting"}, {State: "queued"}}}}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				b, err := svc.rounds(q)
				if err != nil || b.Rounds[0].State != "interrupted" || b.Rounds[0].Items[0].State != "liked" || b.Rounds[0].Items[1].State != "uncertain" || b.Rounds[0].Items[2].State != "cancelled" {
					t.Fatal(b, err)
				}
				return
			}
			req := dyDeliveryRequest{Action: "preview", Operation: "like"}
			v, e := svc.deliver(t.Context(), q, req)
			if e != nil {
				t.Fatal(e)
			}
			req.Action = "start"
			req.Confirm = v.(map[string]any)["proof"].(string)
			forged := req
			forged.Drafts = []selection{{ID: "9"}}
			if _, e = svc.deliver(t.Context(), q, forged); e == nil {
				t.Fatal("injected selection accepted")
			}
			var calls, clicks atomic.Int32
			next := make(chan struct{})
			resume := make(chan struct{})
			lib.submit = func(ctx context.Context, before func(context.Context) error) (string, string, error) {
				n := calls.Add(1)
				if n == 2 {
					close(next)
					select {
					case <-resume:
					case <-ctx.Done():
						return "", "", ctx.Err()
					}
				}
				if e := before(ctx); e != nil {
					return "", "", e
				}
				if n == 2 && mode == "complete" {
					return "already", "", nil
				}
				if n == 3 {
					return "skipped", "", nil
				}
				clicks.Add(1)
				if n == 2 {
					return "uncertain", "", nil
				}
				return "liked", "", nil
			}
			if mode == "restored" {
				changeFilterTwice(t, svc, q)
				if _, e = svc.deliver(t.Context(), q, req); e == nil {
					t.Fatal("reused like preview after restoring words")
				}
				return
			}
			if mode == "changed" {
				lib.set.Snapshot = "refreshed"
				if _, e = svc.deliver(t.Context(), q, req); e == nil {
					t.Fatal("stale preview accepted")
				}
				return
			}
			v, e = svc.deliver(t.Context(), q, req)
			if e != nil {
				t.Fatal(e)
			}
			select {
			case <-next:
			case <-time.After(4 * time.Second):
				t.Fatal("second row not reached")
			}
			if mode == "filter" {
				changeFilterTwice(t, svc, q)
			}
			if mode == "account" {
				lib.revoked.Store(true)
			}
			if mode == "cancel" {
				if _, e = svc.deliver(t.Context(), q, dyDeliveryRequest{Action: "cancel", Job: v.(dyDelivery).ID}); e != nil {
					t.Fatal(e)
				}
			}
			close(resume)
			for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				b, e := svc.rounds(q)
				if e != nil {
					t.Fatal(e)
				}
				r := b.Rounds[0]
				if r.State == "running" {
					continue
				}
				if r.Operation != "like" || r.Items[0].State != "liked" || r.State != map[string]string{"partial": "partial", "cancel": "cancelled", "account": "changed", "filter": "changed", "complete": "completed"}[mode] {
					t.Fatal(r)
				}
				if mode == "complete" {
					if r.Items[1].State != "already" || r.Items[2].State != "skipped" || r.Items[3].State != "liked" || clicks.Load() != 2 {
						t.Fatal(r)
					}
				} else if r.Items[2].State != "cancelled" || calls.Load() != 2 || (mode == "partial") != (clicks.Load() == 2) {
					t.Fatal(r)
				}
				if _, e = svc.deliver(t.Context(), q, req); e == nil {
					t.Fatal("replay")
				}
				return
			}
			t.Fatal("timeout")
		})
	}
}
