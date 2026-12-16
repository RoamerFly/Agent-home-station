package biliplatform

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"wechat-bot/internal/workbench/bilibili"
)

// CommentWrite describes the target already verified by the caller. Keep
// every identifier as text, including dynamic wrappers and nested replies.
type CommentWrite struct {
	Action       string
	OID, Type    string
	Root, Target string
	Message      string
	Liked        bool
}

var ErrCleanupThread = errors.New("主评论带有楼中楼，需单独勾选确认")

// LiveTarget requires a complete floor before deciding that a reply is
// missing or that a moderator can delete a root without its own confirmation.
func (w CommentWrite) LiveTarget(ctx context.Context, get Get, mid string, automatic, protectChildren bool) (map[string]any, bool, error) {
	root, children, err := Thread(ctx, get, w.OID, w.Type, w.Root)
	if err != nil {
		return nil, false, err
	}
	if protectChildren && w.Action == "delete" && (w.Target == "" || w.Target == w.Root) && len(children) > 0 {
		return nil, false, ErrCleanupThread
	}
	return bilibili.IndexReplies(mid, root, children).Target(w.Target, w.Action == "reply", automatic, w.Message)
}

// Form runs before reserving a submission. Do not copy fields from other
// actions into a request, even when the caller uses a shared input struct.
func (w CommentWrite) Form(csrf string) (string, url.Values, error) {
	if csrf == "" || !biliInteger.MatchString(w.OID) || !biliInteger.MatchString(w.Type) || !biliInteger.MatchString(w.Root) || !biliInteger.MatchString(w.Target) {
		return "", nil, errors.New("请重新核对登录账号、作品和目标评论")
	}
	q := url.Values{"oid": {w.OID}, "type": {w.Type}, "csrf": {csrf}, "csrf_token": {csrf}}
	switch w.Action {
	case "reply":
		if strings.TrimSpace(w.Message) == "" {
			return "", nil, errors.New("回复正文不能为空")
		}
		q.Set("root", w.Root)
		q.Set("parent", w.Target)
		q.Set("message", w.Message)
		q.Set("plat", "1")
		return ReplyAdd, q, nil
	case "like":
		q.Set("rpid", w.Target)
		q.Set("action", "0")
		if w.Liked {
			q.Set("action", "1")
		}
		return ReplyAction, q, nil
	case "delete":
		q.Set("rpid", w.Target)
		return ReplyDelete, q, nil
	default:
		return "", nil, errors.New("未知的评论操作")
	}
}

// MatchReaction only trusts an explicit live observation. Missing or
// ambiguous action data cannot confirm an unlike.
func MatchReaction(action string, liked bool) bool {
	return liked && action == "1" || !liked && action == "0"
}

// CleanupBlockForm is used only after a separate deletion receipt and
// relationship check. A comment operation never implies a relationship write.
func CleanupBlockForm(author, csrf string) url.Values {
	return url.Values{"fid": {author}, "act": {"5"}, "re_src": {"11"}, "csrf": {csrf}}
}

// Submit takes a freshly verified comment. Reserve only a real write, after
// validating the form. Never retry a transport failure without a receipt.
func (w CommentWrite) Submit(ctx context.Context, live map[string]any, already bool, csrf, mid string, reserve func() error, post func(context.Context, string, url.Values) (map[string]any, error)) (map[string]any, error) {
	if already {
		return map[string]any{"already_replied": true}, nil
	}
	target := w.Target
	if target == "" {
		target = w.Root
		w.Target = target
	}
	if w.Action == "like" && MatchReaction(biliString(live["action"]), w.Liked) {
		matched := map[string]any{"already_liked": w.Liked, "already_unliked": !w.Liked}
		if count := biliString(live["like"]); count == "0" || biliInteger.MatchString(count) {
			matched["like"] = count
		}
		return matched, nil
	}
	path, q, err := w.Form(csrf)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if reserve != nil {
		if err := reserve(); err != nil {
			return nil, err
		}
	}
	result, err := post(ctx, path, q)
	if w.Action == "delete" && TargetMissing(err) {
		return map[string]any{"already_deleted": true}, nil
	}
	if w.Action != "reply" {
		return result, err
	}
	if err == nil && result != nil {
		reply := biliMap(result["reply"])
		if reply == nil && biliInteger.MatchString(biliCommentID(result, "rpid")) {
			reply = map[string]any{
				"rpid_str": biliCommentID(result, "rpid"), "root_str": w.Root,
				"parent_str": target, "ctime": time.Now().Unix(), "mid": mid,
				"content": map[string]any{"message": w.Message},
			}
			result["reply"] = reply
		}
	}
	return result, err
}
