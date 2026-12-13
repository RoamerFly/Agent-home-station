package station

import "wechat-bot/internal/workbench/douyin"

type localDouyinNoticeReplyProof = douyin.Proof
type localDouyinReplyComment = douyin.Comment
type localDouyinNoticeReplyDecision = douyin.Decision

func classifyLocalDouyinNoticeReply(p localDouyinNoticeReplyProof) localDouyinNoticeReplyDecision {
	return douyin.Classify(p)
}
