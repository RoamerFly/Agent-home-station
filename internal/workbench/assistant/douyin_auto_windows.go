package assistant

import (
	"context"
	"errors"
	"strings"

	"wechat-bot/internal/workbench/reviewdata"
)

// Pin both sides of the connection. Reconnecting to the same model name
// cannot silently reactivate an approval from an old login or persona.
func (s *Store) DouyinModel(ctx context.Context) (reviewdata.AutoReplyModel, error) {
	var out reviewdata.AutoReplyModel
	if s.app != "douyin" {
		return out, errChanged
	}
	cfg, e := s.read()
	if e != nil {
		return out, e
	}
	var v interaction
	label, e := (&reviewer{Store: s}).pinModel(ctx, cfg, &v)
	if e != nil {
		return out, e
	}
	latest, e := s.read()
	if e != nil || latest != cfg || ctx.Err() != nil {
		return out, errChanged
	}
	return reviewdata.AutoReplyModel{Config: cfg.Revision, Station: v.Station, Persona: v.Persona, Label: label, Inherit: cfg.Inherit}, nil
}

// The desktop also calls the local check under its account lock. Do not
// reenter ActiveAccount here. An intentionally emptied draft is protected.
func (s *Store) CheckDouyinReply(ctx context.Context, in reviewdata.AutoReplyInput, remote bool) error {
	if remote {
		m, e := s.DouyinModel(ctx)
		if e != nil || m != in.Model {
			return errChanged
		}
	}
	cfg, err := s.read()
	if err != nil || s.app != "douyin" || in.Model.Config == "" || cfg.Revision != in.Model.Config || ctx.Err() != nil {
		return errChanged
	}
	t := Target{Scope: "account", Account: in.Owner, Work: in.Work, ID: in.ID}
	var d Draft
	if err := s.record("draft-"+t.digest()+".bin", &d, nil); err != nil {
		return err
	}
	if d.Revision != "" || d.Text != "" {
		return reviewdata.ErrDraftProtected
	}
	var rules interaction
	if err := s.record((reviewRequest{Account: in.Owner}).controls(), &rules, nil); err != nil {
		return err
	}
	words := strings.Fields(rules.Keywords)
	if skipText(words, in.Text) || skipText(words, in.Root) || skipText(words, in.Parent) {
		return reviewdata.ErrFiltered
	}
	return ctx.Err()
}

func (s *Store) ComposeDouyinReply(ctx context.Context, in reviewdata.AutoReplyInput) (string, error) {
	q := reviewRequest{Account: in.Owner, Work: in.Work}
	release, e := (&reviewer{Store: s}).lease(q)
	if e != nil {
		return "", errReviewBusy
	}
	defer release()
	if err := s.CheckDouyinReply(ctx, in, true); err != nil {
		return "", err
	}
	p := prompt{Author: in.Author, Message: in.Text, Root: in.Root}
	if in.Parent != "" {
		p.Root = "主评论：" + in.Root + "\n对方直接回复的我的评论：" + in.Parent
	}
	result, err := s.generate(ctx, generateRequest{Target: q.target(in.ID), Comment: p, Revision: in.Model.Config, expectedStation: in.Model.Station, expectedPersona: in.Model.Persona,
		guard: func(c context.Context) error { return s.CheckDouyinReply(c, in, false) }})
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(result.Text)
	if result.Notice != "" || text == "" {
		return "", errors.New("未取得可用的自动回复或用量记录")
	}
	return text, nil
}
