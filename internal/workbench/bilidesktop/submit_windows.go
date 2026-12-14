package bilidesktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

func unsent(s string) bilibili.Outcome      { return bilibili.Outcome{State: "not_submitted", Reason: s} }
func unavailable(s string) bilibili.Outcome { return bilibili.Outcome{State: "unavailable", Reason: s} }

func (l *Library) CurrentLogin(mid, login string) bool {
	a, err := l.session()
	return err == nil && mid != "" && a.MID == mid && a.Revision == login
}

func interactionSnapshot(rootID string, root map[string]any, children []map[string]any) bilibili.Snapshot {
	live := bilibili.Snapshot{Checked: 1, Roots: []map[string]any{comment(root)}, Threads: map[string][]map[string]any{}}
	for _, child := range children {
		live.Threads[rootID] = append(live.Threads[rootID], comment(child))
	}
	return live
}

// Submit rechecks ownership and the whole live thread under the same lock
// used by login and refresh. The caller must durably reserve before POST.
func (l *Library) Submit(ctx context.Context, in bilibili.Submission, reserve func() error) bilibili.Outcome {
	release, err := hostfile.TryLock(filepath.Join(l.dir, "sync.lock"))
	if err != nil {
		return unsent("正在同步或更换账号，请稍后重新确认")
	}
	defer release()
	a, err := l.session()
	if err != nil || a.MID == "" || a.MID != in.MID || a.Revision != in.Login {
		return unsent("账号已变化")
	}
	auth := http.Request{Header: http.Header{"Cookie": []string{a.Cookie}}}
	csrf, err := auth.Cookie("bili_jct")
	if err != nil || csrf.Value == "" {
		return unsent("请重新连接 B 站账号")
	}
	profile, _, err := l.profile(ctx, a.Cookie)
	if err != nil {
		return unsent(err.Error())
	}
	if profile.MID != a.MID {
		return unsent("账号核验不符")
	}
	get := l.reader(a.Cookie)
	view, err := get(ctx, "/x/web-interface/view", url.Values{"bvid": {in.Work}})
	if err != nil {
		return unsent(err.Error())
	}
	if str(view["bvid"]) != in.Work || str(view["aid"]) != in.AID || str(object(view["owner"])["mid"]) != a.MID {
		return unsent("作品编号或作者归属不符")
	}
	if strings.HasPrefix(in.ID, "dm:") {
		return l.submitDanmaku(ctx, in, view, a, csrf.Value, reserve)
	}
	root, children, err := biliplatform.VerifiedThread(ctx, get, in.AID, in.Root)
	if errors.Is(err, biliplatform.ErrMissing) || errors.Is(err, errClosed) {
		return unavailable("原评论已失效或评论区已关闭")
	}
	if err != nil {
		return unsent(err.Error())
	}
	live := interactionSnapshot(in.Root, root, children)
	targets, err := live.Review(a.MID)
	if err != nil || targets.Unknown != 0 {
		return unsent("无法确认楼层作者或回复关系")
	}
	endpoint := biliplatform.ReplyAdd
	var values url.Values
	switch in.Operation {
	case bilibili.Like, bilibili.Unlike:
		endpoint = biliplatform.ReplyAction
		var target *bilibili.ReactionTarget
		for i := range targets.Reactions {
			t := &targets.Reactions[i]
			if t.ID == in.ID && t.Identity == in.Identity {
				target = t
				break
			}
		}
		if target == nil {
			return unavailable("目标已变化或无法核对点赞状态")
		}
		if target.Liked == (in.Operation == bilibili.Like) {
			return bilibili.Outcome{State: "matched", Reason: "平台状态已符合要求，未重复提交"}
		}
		action := "0"
		if in.Operation == bilibili.Like {
			action = "1"
		}
		values = url.Values{"rpid": {in.ID}, "action": {action}}
	case "":
		valid := false
		for _, item := range targets.Items {
			if item.ID == in.ID && item.Identity == in.Identity {
				valid = true
				break
			}
		}
		if !valid {
			return unavailable("评论已变更、已有号主回复或目标失效")
		}
		values = url.Values{"root": {in.Root}, "parent": {in.ID}, "message": {in.Text}, "plat": {"1"}}
	default:
		return unsent("未知的评论操作")
	}
	values.Set("type", "1")
	values.Set("oid", in.AID)
	values.Set("csrf", csrf.Value)
	values.Set("csrf_token", csrf.Value)
	return l.postInteraction(ctx, in, a, endpoint, values, reserve)
}

func (l *Library) postInteraction(ctx context.Context, in bilibili.Submission, a account, endpoint string, values url.Values, reserve func() error) bilibili.Outcome {
	req, err := biliplatform.NewRequest(ctx, endpoint, values, a.Cookie, true)
	if err != nil || ctx.Err() != nil {
		return unsent("提交已停止")
	}
	if err := reserve(); err != nil {
		return unsent(err.Error())
	}
	unknown := bilibili.Outcome{State: "uncertain", Reason: "未取得可核验的回复编号，请在 B 站核对。不会自动重发。"}
	if in.Operation != "" {
		unknown.Reason = "未取得明确的点赞回执，请刷新评论核对，不会自动重试。"
	}
	if endpoint == biliplatform.DanmakuLike {
		unknown.Reason = "弹幕点赞结果待核对，不会自动重试。"
	}
	_, rid, err := biliplatform.Submit(l.client, req, values, a.MID)
	if limit := biliplatform.RateLimit(err); limit != nil {
		return unsent(l.throttle(limit).Error())
	}
	var response *biliplatform.ResponseError
	if endpoint == biliplatform.DanmakuLike {
		if errors.As(err, &response) && response.Code == 65006 {
			return bilibili.Outcome{State: "matched", Reason: "平台已点赞"}
		}
		if err != nil {
			return unknown
		}
		return bilibili.Outcome{State: "accepted", Reason: "平台已受理弹幕点赞"}
	}
	if biliplatform.CommentsClosed(err) || biliplatform.TargetMissing(err) {
		return unavailable("平台确认原评论失效或已关闭")
	}
	if err != nil {
		if errors.As(err, &response) && response.Code != 0 {
			unknown.Reason = fmt.Sprintf("B 站返回 %d，未确认是否受理，请先核对平台记录", response.Code)
		}
		return unknown
	}
	return bilibili.Outcome{State: "accepted", ReplyID: rid, Reason: "平台已受理"}
}
