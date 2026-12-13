package assistant

import (
	"context"
	"errors"
	"testing"
	"wechat-bot/internal/workbench/bilibili"
)

type inspectionFixture struct {
	active bool
	read   func(bilibili.Submission) (string, error)
}

func (f *inspectionFixture) CurrentLogin(mid, login string) bool {
	return f.active && mid == "109" && login == "login"
}
func (f *inspectionFixture) InspectInteraction(_ context.Context, in bilibili.Submission) (string, error) {
	return f.read(in)
}

func TestInspectionIsNotAReceipt(t *testing.T) {
	ctx := t.Context()
	s := &reviewer{New(t.TempDir(), "bilibili"), sampleReview{}, ctx}
	q := reviewRequest{Account: "109", Work: "BV1DEMO00001", Login: "login"}
	it := deliveryItem{reviewRow: reviewRow{ReviewTarget: bilibili.ReviewTarget{ID: "11", Root: "10", Identity: "frozen"}, Draft: "original"}, Outcome: bilibili.Outcome{State: "uncertain", Reason: "lost"}}
	b := deliveryBook{Rounds: []deliveryRound{{ID: "latest", State: "running"}, {ID: "old", State: "uncertain", Work: q.Work, Items: []deliveryItem{it}}}}
	if err := s.record(q.journal(), &b, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	req := inspectionRequest{Account: q.Account, Login: q.Login, Round: "old", ID: it.ID, Work: q.Work, Action: "observe"}
	mock := &inspectionFixture{active: true, read: func(in bilibili.Submission) (string, error) {
		if in.ID != it.ID || in.Text != it.Draft || in.Identity != it.Identity || in.Root != it.Root {
			t.Fatalf("wrong binding %+v", in)
		}
		return "visible", nil
	}}
	for _, key := range []string{"work", "login", "account", "id", "round", "note", "count"} {
		bad := req
		switch key {
		case "work":
			bad.Work = "BV1DEMO00002"
		case "login":
			bad.Login = "stale"
		case "account":
			bad.Account = "202"
		case "id":
			bad.ID = "12"
		case "round":
			bad.Round = "latest"
		case "note":
			bad.Note = "wrong"
		case "count":
			bad.Count = 3
		}
		if _, e := s.inspectInteraction(ctx, mock, bad); e == nil {
			t.Fatal(key)
		}
	}
	if _, e := s.inspectInteraction(ctx, mock, req); e != nil {
		t.Fatal(e)
	}
	if _, e := s.inspectInteraction(ctx, mock, req); !errors.Is(e, errConflict) {
		t.Fatal(e)
	}
	req.Count = 1
	mock.read = func(bilibili.Submission) (string, error) {
		other := req
		other.Action = "note"
		other.Note = "other window"
		if _, err := s.inspectInteraction(ctx, mock, other); err != nil {
			t.Fatal(err)
		}
		return "stale", nil
	}
	if _, e := s.inspectInteraction(ctx, mock, req); !errors.Is(e, errConflict) {
		t.Fatal(e)
	}
	req.Count = 2
	mock.read = func(bilibili.Submission) (string, error) { mock.active = false; return "late", nil }
	if _, e := s.inspectInteraction(ctx, mock, req); !errors.Is(e, errApproval) {
		t.Fatal(e)
	}
	mock.active = true
	mock.read = func(bilibili.Submission) (string, error) { return "", errors.New("offline") }
	if _, e := s.inspectInteraction(ctx, mock, req); e == nil {
		t.Fatal("offline")
	}
	var disk deliveryBook
	if err := s.record(q.journal(), &disk, nil); err != nil {
		t.Fatal(err)
	}
	entry := disk.Rounds[1].Items[0]
	if entry.Outcome != it.Outcome || len(entry.Checks) != 2 || entry.Checks[0].Text != "visible" || entry.Checks[1].Source != "owner" || entry.Checks[1].Text != "other window" || !disk.blocked(q.Work)[it.ID] || disk.Rounds[0].State != "running" {
		t.Fatalf("changed journal %+v", disk)
	}
}
