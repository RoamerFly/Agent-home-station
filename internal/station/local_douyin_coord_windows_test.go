package station

import (
	"context"
	"errors"
	"testing"

	sb "wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyincoord"
)

func TestDouyinCoordReplyChecksBrowserAndRecordsIntent(t *testing.T) {
	store := douyincoord.New(t.TempDir())
	m := &localDouyinWebLogin{coord: store}
	const owner = "creator"
	submissions := 0
	attempt := func(id, actor, remote string, cancel bool) error {
		req := sb.DouyinInteractionRequest{Kind: "reply_comment", VideoID: "11", CommentID: id, BeforeSubmit: func(context.Context) error {
			book, e := store.Read(owner, "11")
			if e != nil || book[id].Reply != "uncertain" {
				t.Fatal("unsafe submit", book, e)
			}
			if cancel {
				return context.Canceled
			}
			submissions++
			return nil
		}}
		_, err := m.coordinateReply(owner, req, func(in sb.DouyinInteractionRequest) (sb.DouyinInteractionResult, error) {
			if e := in.BindCreator(actor); e != nil {
				return sb.DouyinInteractionResult{State: "cancelled"}, e
			}
			if e := in.BeforeSubmit(t.Context()); e != nil {
				return sb.DouyinInteractionResult{State: "cancelled"}, e
			}
			if remote == "" {
				return sb.DouyinInteractionResult{State: "unknown", Submitted: true}, sb.ErrDouyinInteractionUnknown
			}
			return sb.DouyinInteractionResult{State: "applied", Code: "applied", Submitted: true, RemoteID: remote}, nil
		})
		return err
	}
	if e := attempt("22", "other", "33", false); !errors.Is(e, sb.ErrDouyinWebLoginRequired) {
		t.Fatal(e)
	}
	if e := attempt("22", owner, "33", true); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if e := attempt("22", owner, "33", false); e != nil {
		t.Fatal(e)
	}
	if e := attempt("22", owner, "44", false); !errors.Is(e, douyincoord.ErrDuplicate) {
		t.Fatal(e)
	}
	if e := attempt("55", owner, "33", false); !errors.Is(e, douyincoord.ErrPending) {
		t.Fatal(e)
	}
	if e := attempt("66", owner, "", false); !errors.Is(e, sb.ErrDouyinInteractionUnknown) {
		t.Fatal(e)
	}
	if e := attempt("66", owner, "77", false); !errors.Is(e, douyincoord.ErrPending) {
		t.Fatal(e)
	}
	book, e := store.Read(owner, "11")
	if e != nil || book["22"].ReplyID != "33" || book["55"].Reply != "uncertain" || book["66"].Reply != "uncertain" || submissions != 3 {
		t.Fatal(book, e, submissions)
	}
}
