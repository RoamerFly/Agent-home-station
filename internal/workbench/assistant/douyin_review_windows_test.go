package assistant

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"wechat-bot/internal/workbench/reviewdata"
)

type dyTestDesktop struct {
	douyinLibrary
	set    reviewdata.ReviewSet
	submit func(context.Context, func(context.Context) error) (string, string, error)
}

func (d *dyTestDesktop) Review(context.Context, string, string, string) (reviewdata.ReviewSet, error) {
	return d.set, nil
}
func (d *dyTestDesktop) CanReply(account, login string) bool {
	return account == "owner" && login == "session"
}
func (d *dyTestDesktop) SubmitReviewed(ctx context.Context, owner, login, work string, t reviewdata.ReviewTarget, version string, before func(context.Context) error) (string, string, error) {
	return d.submit(ctx, before)
}

func TestDouyinReviewDeliveryScope(t *testing.T) {
	for _, scenario := range []string{"cancel", "switch", "filter", "before-filter", "uncertain", "restart", "changed-draft", "changed-selection", "stale-login"} {
		t.Run(scenario, func(t *testing.T) {
			d := &dyTestDesktop{set: reviewdata.ReviewSet{Snapshot: "snapshot", Targets: map[string]reviewdata.ReviewTarget{
				"1": {ID: "1", Root: "1", Text: "root", Identity: "first"},
				"2": {ID: "2", Root: "1", Text: "child", Identity: "second"},
			}}}
			st := New(t.TempDir(), "douyin")
			st.ActiveAccount = func() (string, error) { return "owner", nil }
			svc := dyService{&reviewer{st, d, t.Context()}, d}
			q := reviewRequest{Login: "session", Account: "owner", Work: "11"}
			cfg := settings{Options: Options{Revision: "ai", Source: "independent"}}
			if err := st.record("model.bin", &cfg, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			job := reviewJob{reviewStatus: reviewStatus{ID: "job", State: "completed"}, Scope: reviewScope{Revision: "ai", Login: q.Login, Snapshot: d.set.Snapshot}, IDs: []string{"1", "2"}}
			if err := st.record(q.name()+".bin", &job, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			in := dyDeliveryRequest{Action: "preview", Job: "job"}
			for _, id := range job.IDs {
				draft, e := st.draft(q.target(id), &Draft{Text: "text " + id})
				if e != nil {
					t.Fatal(e)
				}
				in.Drafts = append(in.Drafts, selection{id, draft.Revision})
			}
			if scenario == "restart" {
				_, e := svc.ledger(q, func(b *dyLedger) error {
					b.Rounds = []dyDelivery{{ID: "old", State: "running", Items: []dyDeliveryRow{{State: "accepted"}, {State: "submitting"}, {State: "queued"}}}}
					return nil
				})
				if e != nil {
					t.Fatal(e)
				}
				b, e := svc.rounds(q)
				if e != nil || b.Rounds[0].State != "interrupted" || b.Rounds[0].Items[0].State != "accepted" || b.Rounds[0].Items[1].State != "uncertain" || b.Rounds[0].Items[2].State != "cancelled" {
					t.Fatal(b, e)
				}
				return
			}
			preview, e := svc.deliver(t.Context(), q, in)
			if e != nil {
				t.Fatal(e)
			}
			in.Confirm = preview.(map[string]any)["proof"].(string)
			in.Action = "start"
			var clicks atomic.Int32
			ready, resume := make(chan struct{}), make(chan struct{})
			d.submit = func(ctx context.Context, before func(context.Context) error) (string, string, error) {
				close(ready)
				select {
				case <-resume:
				case <-ctx.Done():
					return "", "", ctx.Err()
				}
				if e := before(ctx); e != nil {
					return "", "", e
				}
				clicks.Add(1)
				return "uncertain", "", nil
			}
			switch scenario {
			case "before-filter":
				changeFilterTwice(t, svc, q)
			case "changed-draft":
				if _, err := st.draft(q.target("2"), &Draft{Revision: in.Drafts[1].Version, Text: "updated"}); err != nil {
					t.Fatal(err)
				}
			case "changed-selection":
				in.Drafts = in.Drafts[1:]
			case "stale-login":
				q.Login = "changed"
			}
			value, e := svc.deliver(t.Context(), q, in)
			if scenario == "before-filter" || scenario == "changed-draft" || scenario == "changed-selection" || scenario == "stale-login" {
				if e == nil {
					t.Fatal("accepted stale approval")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			select {
			case <-ready:
			case <-time.After(4 * time.Second):
				t.Fatal("no action")
			}
			if scenario == "cancel" {
				_, e = svc.deliver(t.Context(), q, dyDeliveryRequest{Action: "cancel", Job: value.(dyDelivery).ID})
			} else if scenario == "filter" {
				changeFilterTwice(t, svc, q)
			} else if scenario == "switch" {
				e = st.ChangeAccount()
			}
			close(resume)
			if e != nil {
				t.Fatal(e)
			}
			for until := time.Now().Add(4 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
				b, e := svc.rounds(q)
				if e != nil {
					t.Fatal(e)
				}
				r := b.Rounds[0]
				if r.State == "running" {
					continue
				}
				want := map[string]string{"cancel": "cancelled", "switch": "changed", "filter": "changed", "uncertain": "partial"}[scenario]
				if r.State != want || r.Items[1].State != "cancelled" || (scenario == "uncertain") != (clicks.Load() == 1) {
					t.Fatal(r, clicks.Load())
				}
				if _, e = svc.deliver(t.Context(), q, in); e == nil {
					t.Fatal("replayed confirmation")
				}
				return
			}
			t.Fatal("worker did not finish")
		})
	}
}
