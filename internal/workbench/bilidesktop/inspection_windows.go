package bilidesktop

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

// InspectInteraction accepts only a target reconstructed from the encrypted
// journal. It uses the same live ownership and thread checks as submission,
// but only GET requests. A matching state cannot prove which attempt caused it.
func (l *Library) InspectInteraction(ctx context.Context, in bilibili.Submission) (string, error) {
	release, err := hostfile.TryLock(filepath.Join(l.dir, "sync.lock"))
	if err != nil {
		return "", errors.New("正在同步或更换账号，请稍后再核对")
	}
	defer release()
	a, err := l.session()
	if err != nil || in.MID == "" || in.MID != a.MID || in.Login != a.Revision {
		return "", errChanged
	}
	profile, _, err := l.profile(ctx, a.Cookie)
	if err != nil {
		return "", err
	}
	if profile.MID != a.MID {
		return "", errChanged
	}
	get := l.reader(a.Cookie)
	view, err := get(ctx, "/x/web-interface/view", url.Values{"bvid": {in.Work}})
	if err != nil {
		return "", err
	}
	aid := str(view["aid"])
	if !positive.MatchString(aid) || str(view["bvid"]) != in.Work || str(object(view["owner"])["mid"]) != a.MID {
		return "", errors.New("作品编号或作者归属不符")
	}
	if strings.HasPrefix(in.ID, "dm:") {
		cid, id, ok := biliplatform.DanmakuTarget(in.ID)
		if !ok || in.Operation != bilibili.Like || !biliplatform.HasDanmakuPart(aid, view, cid) {
			return "", errors.New("无法核对弹幕所属的分 P")
		}
		data, err := get(ctx, biliplatform.DanmakuStats, url.Values{"oid": {cid}, "ids": {id}})
		if err != nil {
			return "", err
		}
		liked, err := biliplatform.DanmakuLiked(data, id)
		if err != nil {
			return "", err
		}
		if liked {
			return "当前账号已点赞这条弹幕", nil
		}
		return "当前账号未点赞这条弹幕", nil
	}
	root, children, err := biliplatform.VerifiedThread(ctx, get, aid, in.Root)
	if errors.Is(err, biliplatform.ErrMissing) || errors.Is(err, errClosed) {
		return "原评论不可见或评论区已关闭，无法判定", nil
	}
	if err != nil {
		return "", err
	}
	return inspectThread(in, root, children)
}

func inspectThread(in bilibili.Submission, root map[string]any, children []map[string]any) (string, error) {
	snap := interactionSnapshot(in.Root, root, children)
	set, err := snap.Review(in.MID)
	if err != nil || set.Unknown != 0 {
		return "", errors.New("无法核对楼层作者或回复关系")
	}
	target, ok := set.Targets[in.ID]
	if !ok || target.Identity != in.Identity {
		return "原评论已变化或不可见，无法判定", nil
	}
	switch in.Operation {
	case bilibili.Like, bilibili.Unlike:
		for _, t := range set.Reactions {
			if t.ID != in.ID {
				continue
			}
			if t.Liked {
				return "当前账号已点赞这条评论", nil
			}
			return "当前账号未点赞这条评论", nil
		}
		return "", errors.New("平台未返回这条评论的点赞状态")
	case "":
		var matches []string
		for _, row := range snap.Threads[in.Root] {
			if id(row, "mid") != in.MID {
				continue
			}
			parent := id(row, "parent")
			if parent == "0" || parent == "" {
				parent = in.Root
			}
			if parent == in.ID && strings.TrimSpace(in.Text) != "" && str(object(row["content"])["message"]) == in.Text {
				matches = append(matches, id(row, "rpid"))
			}
		}
		if len(matches) == 0 {
			return "当前楼层未见本账号对该评论的同文回复，无法判定是否送达", nil
		}
		return "本账号对该评论有同文回复，候选编号 " + strings.Join(matches, "、"), nil
	default:
		return "", errChanged
	}
}
