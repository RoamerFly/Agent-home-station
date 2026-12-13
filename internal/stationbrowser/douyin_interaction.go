package stationbrowser

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// DouyinInteractionRequest describes one narrow, user-authorized interaction
// with one fixed Douyin video.  It is deliberately not a general browser
// command interface.
type DouyinInteractionRequest struct {
	// Independent desktop submissions also bind the signed-in creator,
	// rendered author and exact thread. Empty fields retain legacy behavior.
	CreatorAccount, ExpectedAuthorID, RootCommentID string
	Note                                            bool
	VideoID                                         string
	Kind                                            string // like or reply_comment
	CommentID                                       string
	Text                                            string
	Desired                                         bool
	Submitted                                       bool
	RemoteID                                        string
	// ExpectedCommentSHA256 is signed in by the host after reading the exact
	// parent comment. It is not model-provided text and prevents a delayed
	// reply from being sent to edited/replaced comment content.
	ExpectedCommentSHA256 string
	// BindCreator binds station replies to the authenticated browser before
	// the durable intent. It cannot supply or override the observed identity.
	BindCreator        func(string) error
	BeforeSubmit       func(context.Context) error
	expectedParentText string
}

type DouyinInteractionResult struct {
	State     string // unknown, applied, failed, cancelled
	RemoteID  string
	Code      string
	Submitted bool
}

const (
	DouyinInteractionLike         = "like"
	DouyinInteractionReplyComment = "reply_comment"
	DouyinInteractionUnknown      = "unknown"
	DouyinInteractionApplied      = "applied"
	DouyinInteractionFailed       = "failed"
	DouyinInteractionCancelled    = "cancelled"
)

var (
	ErrDouyinInteractionUnavailable = errors.New("抖音互动暂时无法安全执行")
	ErrDouyinInteractionInput       = errors.New("抖音互动请求无效")
	ErrDouyinInteractionUnknown     = errors.New("抖音互动结果尚未确认")
	ErrDouyinInteractionRejected    = errors.New("抖音拒绝了这次互动")
)

var (
	douyinInteractionHash    = regexp.MustCompile(`^[a-f0-9]{64}$`)
	douyinInteractionVideoID = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
)

func validDouyinInteraction(in DouyinInteractionRequest) bool {
	if in.CreatorAccount != "" || in.ExpectedAuthorID != "" || in.RootCommentID != "" || in.Note {
		if in.Kind != DouyinInteractionReplyComment || in.CreatorAccount == "" || !douyinAuthorID.MatchString(in.ExpectedAuthorID) ||
			(in.RootCommentID != "" && (!douyinCommentID.MatchString(in.RootCommentID) || in.CommentID == in.RootCommentID)) {
			return false
		}
	}
	if !douyinInteractionVideoID.MatchString(in.VideoID) || (in.Kind != DouyinInteractionLike && in.Kind != DouyinInteractionReplyComment) {
		return false
	}
	if in.Kind == DouyinInteractionLike {
		return in.CommentID == "" && in.Text == "" && in.ExpectedCommentSHA256 == ""
	}
	if !douyinCommentID.MatchString(in.CommentID) {
		return false
	}
	if in.Submitted {
		return in.Text == "" && in.ExpectedCommentSHA256 == "" && in.BeforeSubmit == nil &&
			(in.RemoteID == "" || douyinCommentID.MatchString(in.RemoteID))
	}
	return in.RemoteID == "" && strings.TrimSpace(in.Text) != "" && douyinInteractionHash.MatchString(in.ExpectedCommentSHA256)
}
