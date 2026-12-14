package assistant

import (
	"context"
	"errors"
	"testing"
	"time"

	"wechat-bot/internal/workbench/bilibili"
)

type testDelivery struct {
	sampleReview
	reserved chan struct{}
	resume   chan struct{}
}

func (*testDelivery) CurrentLogin(mid, login string) bool { return mid == "109" && login == "login" }
func (l *testDelivery) Review(ctx context.Context, mid, login, work string) (bilibili.ReviewSet, error) {
	set, err := l.sampleReview.Review(ctx, mid, login, work)
	for i := range set.Items {
		set.Items[i].Identity = "synthetic"
	}
	return set, err
}
func (l *testDelivery) Submit(ctx context.Context, in bilibili.Submission, reserve func() error) bilibili.Outcome {
	if err := reserve(); err != nil {
		return bilibili.Outcome{State: "not_submitted", Reason: err.Error()}
	}
	close(l.reserved)
	select {
	case <-ctx.Done():
		return bilibili.Outcome{State: "uncertain"}
	case <-l.resume:
		return bilibili.Outcome{State: "accepted", ReplyID: "999"}
	}
}

type directDelivery struct{ *testDelivery }

func (l directDelivery) Review(ctx context.Context, mid, login, work string) (bilibili.ReviewSet, error) {
	set, err := l.testDelivery.Review(ctx, mid, login, work)
	set.Targets = map[string]bilibili.ReviewTarget{"13": {ID: "13", Root: "11", Text: "third party", Identity: "unique"}}
	return set, err
}

func TestDirectReplyPreview(t *testing.T) {
	lib := directDelivery{&testDelivery{}}
	s := New(t.TempDir(), "bilibili")
	s.ActiveAccount = func() (string, error) { return "109", nil }
	r := &reviewer{s, lib, t.Context()}
	q := reviewRequest{Action: "preview", Account: "109", Login: "login", Work: "BV1DEMO00001"}
	d, err := r.draft(q.target("13"), &Draft{Text: "指定回复"})
	if err != nil {
		t.Fatal(err)
	}
	in := deliveryRequest{reviewRequest: q, Drafts: []selection{{"13", d.Revision}}}
	for _, tc := range []struct {
		comment string
		batch   bool
	}{{"", false}, {"11", false}, {"13", true}} {
		in.Comment, in.Batch = tc.comment, tc.batch
		if _, err := r.delivery(t.Context(), lib, in); err == nil {
			t.Fatalf("unexpected preview %+v", tc)
		}
	}
	in.Comment, in.Batch = "13", false
	p, err := r.delivery(t.Context(), lib, in)
	if err != nil || !p.Round.Direct || p.Round.Batch || len(p.Round.Items) != 1 || p.Round.Items[0].ID != "13" || p.Round.Items[0].Root != "11" || p.Proof == "" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestDeliveryApprovalAndCancel(t *testing.T) {
	root := t.TempDir()
	lib := &testDelivery{reserved: make(chan struct{}), resume: make(chan struct{})}
	window := func() *reviewer {
		s := New(root, "bilibili")
		s.ActiveAccount = func() (string, error) { return "109", nil }
		return &reviewer{s, lib, t.Context()}
	}
	left, right := window(), window()
	q := reviewRequest{Action: "preview", Account: "109", Login: "login", Work: "BV1DEMO00001"}
	request := deliveryRequest{reviewRequest: q}
	for _, id := range []string{"11", "12"} {
		d, err := left.draft(q.target(id), &Draft{Text: "checked"})
		if err != nil {
			t.Fatal(err)
		}
		request.Drafts = append(request.Drafts, selection{id, d.Revision})
	}
	plan, err := left.delivery(t.Context(), lib, request)
	if err != nil {
		t.Fatal(err)
	}
	d, err := right.draft(q.target("11"), &Draft{Text: "changed", Revision: request.Drafts[0].Version})
	if err != nil {
		t.Fatal(err)
	}
	request.Action, request.Confirm = "confirm", plan.Proof
	if _, err = left.delivery(t.Context(), lib, request); !errors.Is(err, errApproval) {
		t.Fatal("stale draft", err)
	}
	request.Drafts[0].Version = d.Revision
	if _, err = right.delivery(t.Context(), lib, request); !errors.Is(err, errApproval) {
		t.Fatal("stale confirmation", err)
	}
	request.Action = "preview"
	plan, err = left.delivery(t.Context(), lib, request)
	if err != nil {
		t.Fatal(err)
	}
	request.Action, request.Confirm = "confirm", plan.Proof
	start, err := left.delivery(t.Context(), lib, request)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-lib.reserved:
	case <-time.After(3 * time.Second):
		t.Fatal("no reservation")
	}
	if _, err = right.delivery(t.Context(), lib, request); !errors.Is(err, errDispatch) {
		t.Fatal("duplicated", err)
	}
	b, err := right.book(q)
	if err != nil || b.Rounds[0].Items[0].State != "uncertain" {
		t.Fatal("missing reservation", err)
	}
	cancel := deliveryRequest{reviewRequest: q}
	cancel.Action, cancel.Previous = "cancel", start.Round.ID
	if _, err = right.delivery(t.Context(), lib, cancel); err != nil {
		t.Fatal(err)
	}
	close(lib.resume)
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		b, err = right.book(q)
		if err != nil || time.Now().After(end) {
			t.Fatal(err)
		}
		r := b.Rounds[0]
		if r.State == "running" {
			continue
		}
		if r.State != "cancelled" || r.Items[0].ReplyID != "999" || r.Items[1].State != "cancelled" {
			t.Fatalf("bad cancel: %+v", r)
		}
		break
	}
	if _, err = right.delivery(t.Context(), lib, request); err == nil {
		t.Fatal("confirmation replayed")
	}
}

func TestRecoveryPreservesUncertainDelivery(t *testing.T) {
	q := reviewRequest{Account: "109", Work: "BV1DEMO00001"}
	s := &reviewer{New(t.TempDir(), "bilibili"), sampleReview{}, t.Context()}
	var b deliveryBook
	if err := s.record(q.journal(), &b, func() error {
		r := deliveryRound{ID: "orphan", State: "running", Work: q.Work}
		for id, state := range map[string]string{"1": "accepted", "2": "uncertain", "3": "queued"} {
			r.Items = append(r.Items, deliveryItem{reviewRow: reviewRow{ReviewTarget: bilibili.ReviewTarget{ID: id}}, Outcome: bilibili.Outcome{State: state}})
		}
		b.Rounds = []deliveryRound{r}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.book(q)
	if err != nil || recovered.Rounds[0].State != "uncertain" {
		t.Fatal("lost ambiguous reply", err)
	}
	blocked := recovered.blocked(q.Work)
	if !blocked["1"] || !blocked["2"] || blocked["3"] {
		t.Fatal(blocked)
	}
}
