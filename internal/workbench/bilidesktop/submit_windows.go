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

// Resolve the wrapper again on every submission and read-only receipt check.
// Never redirect an approved action to a repost's embedded video.
func interactionArea(ctx context.Context, get biliplatform.Get, in bilibili.Submission) (biliplatform.OwnedContent, error) {
	if id := bilibili.DynamicID(in.Work); id != "" {
		if !positive.MatchString(in.AID) || !positive.MatchString(in.AreaType) || !positive.MatchString(in.Root) || !positive.MatchString(in.ID) {
			return biliplatform.OwnedContent{}, errChanged
		}
		post, err := biliplatform.OwnedDynamic(ctx, get, in.MID, id)
		if err != nil {
			return biliplatform.OwnedContent{}, err
		}
		if post.OID != in.AID || post.Type != in.AreaType {
			return biliplatform.OwnedContent{}, errors.New("动态评论区已变化，请重新同步评论并确认")
		}
		return post, nil
	}
	return biliplatform.OwnedVideo(ctx, get, in.MID, in.Work, in.AID)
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
	if !positive.MatchString(in.AID) {
		return unsent("作品编号无效，请刷新作品")
	}
	if bilibili.DynamicID(in.Work) != "" && !in.Manual {
		return unsent("动态仅支持单条确认互动")
	}
	area, err := interactionArea(ctx, get, in)
	if err != nil {
		return unsent(err.Error())
	}
	if strings.HasPrefix(in.ID, "dm:") {
		return l.submitDanmaku(ctx, in, area.Data, a, csrf.Value, reserve)
	}
	root, children, err := biliplatform.Thread(ctx, get, area.OID, area.Type, in.Root)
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
	write := biliplatform.CommentWrite{OID: area.OID, Type: area.Type, Root: in.Root, Target: in.ID}
	switch in.Operation {
	case bilibili.Like, bilibili.Unlike:
		write.Action, write.Liked = "like", in.Operation == bilibili.Like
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
		if target.Liked == write.Liked {
			return bilibili.Outcome{State: "matched", Reason: "平台状态已符合要求，未重复提交"}
		}
	case "":
		if in.Manual {
			t, ok := targets.Targets[in.ID]
			if !ok || t.Root != in.Root || t.Identity != in.Identity || t.Missing || t.Text == "" && t.Pictures <= t.RootPictures {
				return unavailable("选中的评论已变化，请刷新后重新确认")
			}
			_, duplicate, err := bilibili.IndexReplies(a.MID, root, children).Target(in.ID, true, false, in.Text)
			if err != nil {
				return unsent(err.Error())
			}
			if duplicate {
				return bilibili.Outcome{State: "matched", Reason: "本账号已向该评论发送相同回复，未重复提交"}
			}
			write.Action, write.Message = "reply", in.Text
			break
		}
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
		write.Action, write.Message = "reply", in.Text
	default:
		return unsent("未知的评论操作")
	}
	endpoint, values, err := write.Form(csrf.Value)
	if err != nil {
		return unsent(err.Error())
	}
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
