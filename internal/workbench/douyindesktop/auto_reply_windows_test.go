package douyindesktop

import (
	"context"
	"errors"
	"testing"
	"time"

	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyincoord"
	"wechat-bot/internal/workbench/reviewdata"
)

type syntheticAI struct {
	pin     reviewdata.AutoReplyModel
	check   func(bool) error
	compose func(reviewdata.AutoReplyInput)
}

func (m *syntheticAI) DouyinModel(context.Context) (reviewdata.AutoReplyModel, error) {
	return m.pin, nil
}
func (m *syntheticAI) CheckDouyinReply(_ context.Context, _ reviewdata.AutoReplyInput, remote bool) error {
	if m.check != nil {
		return m.check(remote)
	}
	return nil
}
func (m *syntheticAI) ComposeDouyinReply(_ context.Context, in reviewdata.AutoReplyInput) (string, error) {
	m.compose(in)
	return "synthetic answer", nil
}

func enableReply(t *testing.T, l *Library, q request) autoStatus {
	t.Helper()
	q.Action = "auto-status"
	r, e := lockedAction(t.Context(), l, q)
	if e != nil {
		t.Fatal(e)
	}
	q.Version = r.(autoStatus).Version
	q.Action = "reply-preview"
	v, e := lockedAction(t.Context(), l, q)
	if e != nil {
		t.Fatal(e)
	}
	q.Proof = v.(map[string]any)["proof"].(string)
	q.Confirm, q.MarkRead, q.Action = true, true, "reply-start"
	r, e = lockedAction(t.Context(), l, q)
	if e != nil {
		t.Fatal(e)
	}
	return r.(autoStatus)
}

func TestDesktopAutoReplyConfirmation(t *testing.T) {
	l, q := relationLibrary(t)
	m := &syntheticAI{pin: reviewdata.AutoReplyModel{Config: "one", Station: "config", Persona: "persona", Label: "fixture", Inherit: true}}
	l.Filtered = func(string, string) (bool, error) { return false, nil }
	l.Responder = m
	q.Version = l.autoView.Version
	q.Action = "reply-preview"
	if _, e := lockedAction(t.Context(), l, q); e == nil {
		t.Fatal("missing reply permission")
	}
	l.session.Replies = true
	r, e := lockedAction(t.Context(), l, q)
	if e != nil {
		t.Fatal(e)
	}
	q.Proof = r.(map[string]any)["proof"].(string)
	q.Action = "reply-start"
	for _, mode := range []string{"no-confirm", "no-mark", "proof", "model", "persona", "stale"} {
		bad := q
		old := m.pin
		bad.Confirm, bad.MarkRead = true, true
		switch mode {
		case "no-confirm":
			bad.Confirm = false
		case "no-mark":
			bad.MarkRead = false
		case "proof":
			bad.Proof = ""
		case "model":
			m.pin.Config = "other"
		case "persona":
			m.pin.Persona = "changed"
		case "stale":
			bad.Version = "other"
		}
		if _, e := lockedAction(t.Context(), l, bad); e == nil {
			t.Fatal(mode)
		}
		m.pin = old
	}
	state := enableReply(t, l, q)
	if state.Likes || !state.Replies {
		t.Fatal(state)
	}
	l.mu.Lock()
	m.pin.Station = "changed"
	a := l.auto
	l.autoView.Next = 1
	a.wake <- struct{}{}
	l.mu.Unlock()
	waitForAuto(t, l, a, 0)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.auto != nil || l.autoView.Replies {
		t.Fatal("scheduled scan with stale model")
	}
}

func TestDesktopAutoReply(t *testing.T) {
	for _, mode := range []string{"both", "stop-like", "stop-reply", "draft", "late-filter", "late-draft", "late-config", "wrong-parent", "uncertain", "sent", "lost", "changed-target", "duplicate", "revoke", "station-before", "station-during"} {
		t.Run(mode, func(t *testing.T) {
			l, q := relationLibrary(t)
			l.session.Replies, l.session.Likes = true, true
			l.Filtered = func(string, string) (bool, error) { return false, nil }
			now := time.Now().Unix() - 1
			original := l.web.notices
			l.web.notices = func(ctx context.Context, path string, in sb.DouyinNoticeRequest, g func() error) (sb.DouyinNoticePage, error) {
				pg, e := original(ctx, path, in, g)
				pg.Items[0].ID = "101"
				pg.Items[0].CreatedAt = now
				if mode == "duplicate" {
					second := pg.Items[0]
					second.ID = "102"
					pg.Items = append(pg.Items, second)
				}
				return pg, e
			}
			calls, likes, sent := 0, 0, 0
			relation := l.web.relation
			l.web.relation = func(ctx context.Context, path string, in sb.DouyinCommentRelationRequest, g func() error) (sb.DouyinCommentRelation, error) {
				row, e := relation(ctx, path, in, g)
				row.CreatedAt = now
				if calls > 0 && mode == "changed-target" {
					row.Text += " changed"
				}
				if calls > 0 && mode == "wrong-parent" && row.CID == "500" {
					row.AuthorUID = "903"
				}
				return row, e
			}
			m := &syntheticAI{pin: reviewdata.AutoReplyModel{Config: "ai", Label: "fixture"}}
			l.Responder = m
			m.check = func(remote bool) error {
				if mode == "draft" || mode == "late-draft" && remote {
					return reviewdata.ErrDraftProtected
				}
				if mode == "late-filter" && remote {
					return reviewdata.ErrFiltered
				}
				if mode == "late-config" && remote {
					return errSession
				}
				return nil
			}
			stationReply := func() {
				lease, e := l.coord.Acquire(l.session.Account, q.Work)
				if e != nil {
					t.Error(e)
					return
				}
				defer lease.Close()
				if e := lease.Put("600", douyincoord.State{Reply: "accepted", ReplyID: "766"}); e != nil {
					t.Error(e)
				}
			}
			if mode == "station-before" {
				stationReply()
			}
			m.compose = func(in reviewdata.AutoReplyInput) {
				if mode == "station-during" {
					stationReply()
				}
				calls++
				if in.Parent != "傍晚六点左右" || in.ID != "600" || in.Root != "日落是在几点？" {
					t.Error("wrong context")
				}
				if mode == "revoke" {
					if _, e := lockedAction(t.Context(), l, request{Action: "notice-disable", Revision: q.Revision}); e != nil {
						t.Error(e)
					}
				}
			}
			l.web.reply = func(ctx context.Context, _ string, in sb.DouyinInteractionRequest, guard func() error) (sb.DouyinInteractionResult, error) {
				var r sb.DouyinInteractionResult
				if in.CommentID != "600" || in.RootCommentID != "400" || in.ExpectedAuthorID != "author_1" || in.Text != "synthetic answer" {
					return r, errors.New("wrong target")
				}
				if e := in.BeforeSubmit(ctx); e != nil {
					return r, e
				}
				if e := guard(); e != nil {
					return r, e
				}
				sent++
				if mode == "lost" {
					return r, sb.ErrDouyinInteractionUnknown
				}
				r.State, r.Code, r.RemoteID = sb.DouyinInteractionApplied, "applied", "90123"
				return r, nil
			}
			l.web.like = func(ctx context.Context, _ string, in sb.DouyinCommentLikeRequest, g func() error) (sb.DouyinCommentLikeResult, error) {
				var r sb.DouyinCommentLikeResult
				if e := in.BeforeSubmit(ctx); e != nil {
					return r, e
				}
				likes++
				r.State, r.Code = sb.DouyinInteractionApplied, "applied"
				return r, nil
			}
			if mode == "uncertain" || mode == "sent" {
				name, b, _ := l.interactions(q.Work)
				b["600"] = interactionRecord{Current: interactionReceipt{Reply: mode}}
				if e := l.save(name, b); e != nil {
					t.Fatal(e)
				}
			}
			status := enableReply(t, l, q)
			dual := mode == "both" || mode == "stop-like" || mode == "stop-reply"
			if dual {
				q.Version, q.Action, q.MarkRead, q.Confirm = status.Version, "auto-start", true, true
				r, e := lockedAction(t.Context(), l, q)
				if e != nil {
					t.Fatal(e)
				}
				if mode != "both" {
					q.Version = r.(autoStatus).Version
					q.Action = map[string]string{"stop-like": "auto-stop", "stop-reply": "reply-stop"}[mode]
					if _, e := lockedAction(t.Context(), l, q); e != nil {
						t.Fatal(e)
					}
				}
			}
			l.mu.Lock()
			a := l.auto
			a.since = now - 5
			if a.replies != nil {
				a.replies.since = a.since
			}
			if a.likes != nil {
				a.likes.since = a.since
			}
			l.mu.Unlock()
			q.Action, q.MarkRead = "notice-sync", true
			if _, e := lockedAction(t.Context(), l, q); e != nil {
				t.Fatal(e)
			}
			total := 1
			if mode == "both" || mode == "duplicate" {
				total = 2
			}
			waitForAuto(t, l, a, total)
			l.profileUse.Lock()
			defer l.profileUse.Unlock()
			l.mu.Lock()
			defer l.mu.Unlock()
			wantCalls, wantLike, wantSent := 1, 0, 0
			if mode == "both" || mode == "stop-reply" {
				wantLike = 1
			}
			if mode == "both" || mode == "stop-like" || mode == "duplicate" || mode == "lost" {
				wantSent = 1
			}
			if mode == "station-before" || mode == "stop-reply" || mode == "uncertain" || mode == "sent" || mode == "draft" {
				wantCalls = 0
			}
			if calls != wantCalls || likes != wantLike || sent != wantSent {
				t.Fatal(calls, likes, sent, l.autoView)
			}
			if mode == "lost" || mode == "late-config" || mode == "revoke" {
				if l.auto != nil {
					t.Fatal("did not stop")
				}
			}
			if mode == "station-before" || mode == "station-during" {
				_, book, e := l.interactions(q.Work)
				if e != nil || book["600"].Current.ReplyID != "766" || l.auto == nil {
					t.Fatal("lost concurrent station reply", e)
				}
			}
			if sent != 0 {
				_, b, e := l.interactions(q.Work)
				r := b["600"].Current
				if e != nil || mode == "lost" && r.Reply != "uncertain" || mode != "lost" && r.ReplyID != "90123" {
					t.Fatal(r, e)
				}
			}
		})
	}
}
