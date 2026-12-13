package assistant

import (
	"errors"
	"testing"

	"wechat-bot/internal/workbench/reviewdata"
)

func TestDouyinAutoGuard(t *testing.T) {
	s := New(t.TempDir(), "douyin")
	s.ActiveAccount = func() (string, error) { return "owner", nil }
	cfg := settings{Options: Options{Revision: "ai", Source: "independent", Provider: "compatible", Base: "http://127.0.0.1:1/v1", Model: "synthetic", Thinking: "off"}}
	if e := s.record("model.bin", &cfg, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	ctx := t.Context()
	model, e := s.DouyinModel(ctx)
	if e != nil || model.Inherit || model.Station != "" || model.Persona != "" {
		t.Fatal(e, model)
	}
	in := reviewdata.AutoReplyInput{Model: model, Owner: "owner", Work: "100", ID: "202", Text: "child", Root: "root", Parent: "parent"}
	if err := s.CheckDouyinReply(ctx, in, true); err != nil {
		t.Fatal(err)
	}
	svc := dyService{reviewer: &reviewer{Store: s}}
	q := reviewRequest{Account: in.Owner, Work: in.Work}
	var v interactionView
	for _, word := range []string{"root", "parent", "child", ""} {
		v, e = svc.filter(q, dyFilterRequest{Action: "keywords", Keywords: &word, Revision: v.Revision})
		if e != nil {
			t.Fatal(e)
		}
		e = s.CheckDouyinReply(ctx, in, false)
		if word != "" && !errors.Is(e, reviewdata.ErrFiltered) || word == "" && e != nil {
			t.Fatal(word, e)
		}
	}
	var d Draft
	for _, text := range []string{"human text", ""} {
		d.Text = text
		d, e = s.draft(q.target(in.ID), &d)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.ComposeDouyinReply(ctx, in); !errors.Is(e, reviewdata.ErrDraftProtected) {
			t.Fatal(e)
		}
	}
	if rows, e := s.generations(nil); e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	if e = s.ChangeAccount(); e != nil {
		t.Fatal(e)
	}
	if e = s.CheckDouyinReply(ctx, in, false); !errors.Is(e, errChanged) {
		t.Fatal(e)
	}
}
