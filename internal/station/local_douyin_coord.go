package station

import (
	"context"
	"errors"

	"wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyincoord"
)

// Keep the shared intent until the browser has either ruled out a click or
// returned a verified receipt. A lost response is never a retry permit.
func reserveDouyinIntent(ctx context.Context, lease *douyincoord.Lease, id string, prior, next douyincoord.State, before func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	next.Version = ""
	if err := lease.Put(id, next); err != nil {
		return err
	}
	if err := before(ctx); err != nil {
		return errors.Join(err, lease.Put(id, prior))
	}
	return nil
}

func (m *localDouyinWebLogin) coordinateLike(prior douyincoord.State, in stationbrowser.DouyinCommentLikeRequest, run func(stationbrowser.DouyinCommentLikeRequest) (stationbrowser.DouyinCommentLikeResult, error)) (stationbrowser.DouyinCommentLikeResult, error) {
	lease, e := m.coord.Acquire(in.CreatorAccount, in.VideoID)
	if e != nil {
		return stationbrowser.DouyinCommentLikeResult{}, e
	}
	defer lease.Close()
	id := in.CommentID
	if lease.Get(id) != prior || prior.Like == "liked" || prior.Like == "uncertain" {
		return stationbrowser.DouyinCommentLikeResult{}, douyincoord.ErrBusy
	}
	before := in.BeforeSubmit
	reserved := false
	in.BeforeSubmit = func(ctx context.Context) error {
		if reserved {
			return douyincoord.ErrPending
		}
		next := prior
		next.LegacyLike = false
		next.Like = "uncertain"
		if err := reserveDouyinIntent(ctx, lease, id, prior, next, before); err != nil {
			return err
		}
		reserved = true
		return nil
	}
	result, err := run(in)
	switch {
	case err == nil && result.State == "applied":
		if result.Code != "already_applied" && !(reserved && result.Code == "applied") {
			return stationbrowser.DouyinCommentLikeResult{State: "unknown"}, douyincoord.ErrPending
		}
		next := prior
		next.LegacyLike = false
		next.Like, next.ManualUnlike, next.Version = "liked", false, ""
		if e := lease.Put(id, next); e != nil {
			return result, e
		}
	case reserved && (result.State == "cancelled" && !result.Submitted || result.Code == "platform_rejected" && result.State == "failed"):
		err = errors.Join(err, lease.Put(id, prior))
	}
	return result, err
}

// Ordinary video links have no creator catalog. Bind them to the browser's
// authenticated UID digest at the same boundary as creator-workbench replies.
func (m *localDouyinWebLogin) coordinateReply(expected string, in stationbrowser.DouyinInteractionRequest, run func(stationbrowser.DouyinInteractionRequest) (stationbrowser.DouyinInteractionResult, error)) (stationbrowser.DouyinInteractionResult, error) {
	var lease *douyincoord.Lease
	defer func() {
		if lease != nil {
			lease.Close()
		}
	}()
	var prior douyincoord.State
	id := in.CommentID
	in.BindCreator = func(actor string) error {
		if actor == "" || expected != "" && actor != expected || lease != nil {
			return stationbrowser.ErrDouyinWebLoginRequired
		}
		var err error
		lease, err = m.coord.Acquire(actor, in.VideoID)
		if err != nil {
			return err
		}
		prior = lease.Get(id)
		switch prior.Reply {
		case "accepted":
			return douyincoord.ErrDuplicate
		case "uncertain":
			return douyincoord.ErrPending
		}
		return nil
	}
	before := in.BeforeSubmit
	reserved := false
	in.BeforeSubmit = func(ctx context.Context) error {
		if lease == nil || reserved || prior.Reply != "" {
			return douyincoord.ErrPending
		}
		next := prior
		next.LegacyReply = false
		next.Reply, next.ReplyID = "uncertain", ""
		if err := reserveDouyinIntent(ctx, lease, id, prior, next, before); err != nil {
			return err
		}
		reserved = true
		return nil
	}
	result, err := run(in)
	switch {
	case result.State == "applied":
		if !reserved || err != nil || result.Code != "applied" || !validLocalDouyinCommentID(result.RemoteID) || result.RemoteID == id || lease.SeenReply(result.RemoteID) {
			return stationbrowser.DouyinInteractionResult{State: "unknown", Code: "receipt_unknown"}, douyincoord.ErrPending
		}
		next := prior
		next.LegacyReply = false
		next.Reply, next.ReplyID, next.Version = "accepted", result.RemoteID, ""
		if e := lease.Put(id, next); e != nil {
			return result, e
		}
	case reserved && (result.State == "cancelled" && !result.Submitted || result.State == "failed" && result.Code == "platform_rejected"):
		err = errors.Join(err, lease.Put(id, prior))
	}
	return result, err
}
