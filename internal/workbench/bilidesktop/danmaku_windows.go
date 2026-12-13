package bilidesktop

import (
	"context"
	"net/url"
	"time"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

// Danmaku reads the live player segments and optionally the monthly history.
// Re-check the login between requests, without holding up a requested logout.
func (l *Library) Danmaku(ctx context.Context, mid, login, work, month string, from, until int64) (string, []biliplatform.Danmaku, bool, error) {
	a, e := l.session()
	if e != nil || mid == "" || a.MID != mid || a.Revision != login {
		return "", nil, false, errChanged
	}
	profile, _, e := l.profile(ctx, a.Cookie)
	if e != nil {
		return "", nil, false, e
	}
	if profile.MID != mid {
		return "", nil, false, errChanged
	}
	view, e := l.reader(a.Cookie)(ctx, "/x/web-interface/view", url.Values{"bvid": {work}})
	if e != nil {
		return "", nil, false, e
	}
	aid := str(view["aid"])
	if !positive.MatchString(aid) || str(view["bvid"]) != work || str(object(view["owner"])["mid"]) != mid {
		return "", nil, false, errChanged
	}
	read := func(ctx context.Context, path string, params url.Values) ([]byte, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
		if !l.CurrentLogin(mid, login) {
			return nil, errChanged
		}
		return l.rawRead(ctx, a.Cookie, path, params)
	}
	rows, limited, e := biliplatform.CollectDanmaku(ctx, read, mid, aid, view, month, from, until)
	if e != nil {
		return "", nil, limited, e
	}
	if !l.CurrentLogin(mid, login) {
		return "", nil, false, errChanged
	}
	return aid, rows, limited, nil
}

func (l *Library) submitDanmaku(ctx context.Context, in bilibili.Submission, view map[string]any, a account, csrf string, reserve func() error) bilibili.Outcome {
	cid, id, ok := biliplatform.DanmakuTarget(in.ID)
	if !ok || in.Operation != bilibili.Like || !biliplatform.HasDanmakuPart(in.AID, view, cid) {
		return unavailable("视频分 P 已变化，未提交弹幕点赞")
	}
	out, err := l.reader(a.Cookie)(ctx, biliplatform.DanmakuStats, url.Values{"oid": {cid}, "ids": {id}})
	if err != nil {
		return unsent(err.Error())
	}
	liked, err := biliplatform.DanmakuLiked(out, id)
	if err != nil {
		return unsent(err.Error())
	}
	if liked {
		return bilibili.Outcome{State: "matched", Reason: "平台已点赞，未重复提交"}
	}
	if ctx.Err() != nil {
		return unsent("弹幕点赞已停止")
	}
	values := url.Values{"oid": {cid}, "dmid": {id}, "op": {"1"}, "platform": {"web_player"}, "csrf": {csrf}}
	return l.postInteraction(ctx, in, a, biliplatform.DanmakuLike, values, reserve)
}
