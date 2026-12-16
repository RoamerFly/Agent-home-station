// Package douyin verifies structured notice and comment evidence for both
// creator desktops. It does not grant access or perform browser operations.
package douyin

import (
	"crypto/sha256"
	"encoding/hex"

	"wechat-bot/internal/stationbrowser"
)

// Proof is the input contract for a notification-driven
// reply. A saved notice supplies only candidate IDs; the target and direct
// parent must also come from current structured comment/reply responses for the
// exact work. This predicate cannot authorize a production reply on its own.
type Proof struct {
	NoticeID              string
	NoticeType            int
	NoticeWorkID          string
	CandidateSource       string
	DetailStatus          string
	DetailID              string
	DetailWorkID          string
	DetailCID             string
	TargetPath            string
	RootPath              string
	RootCandidateID       string
	Candidates            []stationbrowser.DouyinNoticeCandidate
	CreatorUID            string
	NoticeCreatorAccount  string
	WorksCreatorAccount   string
	CurrentCreatorAccount string
	WorkID                string
	ContextReady          bool
	Target                Comment
	Root                  *Comment
	Parent                *Comment
}

// ReplyID identifies a top-level thread ("0" for a top-level comment).
// ReplyToReplyID identifies the direct child parent ("0" when absent).
// A rendered comment card cannot supply these fields reliably.
type Comment struct {
	CID            string
	WorkID         string
	ReplyID        string
	ReplyToReplyID string
	AuthorUID      string
}

type Decision struct {
	Eligible bool
	Reason   string
	CID      string
}

func Classify(p Proof) Decision {
	reject := func(reason string) Decision {
		return Decision{Reason: reason}
	}
	if !validID(p.NoticeID) || !validID(p.WorkID) ||
		p.NoticeWorkID != p.WorkID || !validID(p.Target.CID) ||
		p.Target.WorkID != p.WorkID || !validID(p.Target.AuthorUID) {
		return reject("target_unverified")
	}
	if !verifiedCandidate(p) {
		return reject("target_unverified")
	}
	if !validAccount(p.NoticeCreatorAccount) || p.NoticeCreatorAccount != p.WorksCreatorAccount ||
		p.NoticeCreatorAccount != p.CurrentCreatorAccount {
		return reject("work_owner_unverified")
	}
	if p.CreatorUID != "" {
		if !validID(p.CreatorUID) {
			return reject("work_owner_unverified")
		}
		creatorDigest := sha256.Sum256([]byte(p.CreatorUID))
		if hex.EncodeToString(creatorDigest[:]) != p.CurrentCreatorAccount {
			return reject("work_owner_unverified")
		}
	}
	targetDigest := sha256.Sum256([]byte(p.Target.AuthorUID))
	if hex.EncodeToString(targetDigest[:]) == p.CurrentCreatorAccount {
		return reject("target_unverified")
	}
	if !p.ContextReady {
		return reject("work_context_incomplete")
	}
	if p.Target.ReplyID == "0" && p.Target.ReplyToReplyID == "0" {
		if p.Root != nil || p.Parent != nil || p.RootPath != "" {
			return reject("comment_thread_ambiguous")
		}
		return Decision{Eligible: true, Reason: "top_level_comment", CID: p.Target.CID}
	}
	if !validID(p.Target.ReplyID) || !validID(p.Target.ReplyToReplyID) ||
		p.Target.ReplyID == p.Target.CID || p.Target.ReplyToReplyID == p.Target.CID ||
		p.Target.ReplyID == p.Target.ReplyToReplyID || p.Root == nil || p.Parent == nil {
		return reject("direct_parent_unverified")
	}
	if p.RootPath != "" && p.RootCandidateID != p.Target.ReplyID {
		return reject("direct_parent_unverified")
	}
	if p.CandidateSource == "notice_list" {
		for _, candidate := range p.Candidates {
			if candidate.Path == "comment.parent_id" && candidate.ID != p.Target.ReplyID {
				return reject("direct_parent_unverified")
			}
		}
	}
	root, parent := *p.Root, *p.Parent
	if root.CID != p.Target.ReplyID || root.WorkID != p.WorkID || root.ReplyID != "0" || root.ReplyToReplyID != "0" ||
		!validID(root.AuthorUID) ||
		parent.CID != p.Target.ReplyToReplyID || parent.WorkID != p.WorkID || parent.ReplyID != root.CID ||
		parent.CID == p.Target.CID || !validID(parent.AuthorUID) {
		return reject("direct_parent_not_self_child")
	}
	parentDigest := sha256.Sum256([]byte(parent.AuthorUID))
	if hex.EncodeToString(parentDigest[:]) != p.CurrentCreatorAccount {
		return reject("direct_parent_not_self_child")
	}
	if parent.ReplyToReplyID != "0" && !validID(parent.ReplyToReplyID) {
		return reject("direct_parent_unverified")
	}
	return Decision{Eligible: true, Reason: "reply_to_self_child", CID: p.Target.CID}
}

func verifiedCandidate(p Proof) bool {
	if !TargetPath(p.TargetPath) || len(p.Candidates) == 0 || len(p.Candidates) > 16 ||
		(p.RootPath == "") != (p.RootCandidateID == "") ||
		p.RootPath != "" && (!RootPath(p.RootPath) || !validID(p.RootCandidateID)) {
		return false
	}
	seen := make(map[string]struct{}, len(p.Candidates))
	targets, roots := 0, 0
	for _, candidate := range p.Candidates {
		if !ValidCandidate(candidate) {
			return false
		}
		if _, duplicate := seen[candidate.Path]; duplicate {
			return false
		}
		seen[candidate.Path] = struct{}{}
		if candidate.Path == p.TargetPath && candidate.ID == p.Target.CID {
			targets++
		}
		if p.RootPath != "" && candidate.Path == p.RootPath && candidate.ID == p.RootCandidateID {
			roots++
		}
		if p.CandidateSource == "notice_list" && candidate.Path != "comment.comment.cid" && candidate.Path != "comment.parent_id" {
			return false
		}
		if p.CandidateSource == "notice_list" && candidate.Path == "comment.comment.cid" && candidate.ID != p.Target.CID ||
			p.CandidateSource == "notice_detail" && TargetPath(candidate.Path) && candidate.ID != p.Target.CID {
			return false
		}
	}
	if targets != 1 || p.RootPath != "" && roots != 1 {
		return false
	}
	switch p.CandidateSource {
	case "notice_detail":
		return p.DetailStatus == "observed_candidate" && p.DetailID == p.NoticeID &&
			p.DetailWorkID == p.WorkID && p.DetailCID == p.Target.CID
	case "notice_list":
		return p.NoticeType == 31 && (p.DetailStatus == "not_observed" || p.DetailStatus == "partial") &&
			p.DetailID == "" && p.DetailWorkID == "" && p.DetailCID == "" &&
			p.TargetPath == "comment.comment.cid" && (p.RootPath == "" || p.RootPath == "comment.parent_id")
	}
	return false
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > 20 || id[0] == '0' {
		return false
	}
	for _, c := range id {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func validAccount(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}

func TargetPath(path string) bool {
	switch path {
	case "cid", "real_cid", "comment.cid", "comment.comment.cid", "reply_comment.cid":
		return true
	}
	return false
}

func RootPath(path string) bool {
	switch path {
	case "reply_id", "comment.parent_id", "comment.reply_id", "comment.comment.reply_id", "reply_comment.reply_id":
		return true
	}
	return false
}

func ValidCandidate(candidate stationbrowser.DouyinNoticeCandidate) bool {
	switch candidate.Path {
	case "cid", "real_cid", "reply_id", "reply_to_reply_id", "user.uid",
		"comment.cid", "comment.parent_id", "comment.reply_id", "comment.reply_to_reply_id", "comment.user.uid",
		"comment.comment.cid", "comment.comment.reply_id", "comment.comment.reply_to_reply_id",
		"reply_comment.cid", "reply_comment.reply_id", "reply_comment.reply_to_reply_id", "reply_comment.user.uid":
	default:
		return false
	}
	if len(candidate.ID) < 1 || len(candidate.ID) > 20 || candidate.ID[0] == '0' {
		return false
	}
	for _, digit := range candidate.ID {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func NormalizeDetail(item stationbrowser.DouyinNotice, detail stationbrowser.DouyinNoticeDetail, creatorAccount string) (string, map[string]string, error) {
	if detail.NoticeID != item.ID || item.WorkID != "" && detail.WorkID != "" && detail.WorkID != item.WorkID ||
		detail.RequestType != 0 && detail.RequestType != item.Type ||
		detail.NoticeType != 0 && detail.NoticeType != item.Type ||
		item.CreatedAt > 0 && detail.CreatedAt > 0 && item.CreatedAt != detail.CreatedAt {
		return "conflict", nil, nil
	}
	if item.WorkID == "" || detail.WorkID == "" || !validID(item.WorkID) {
		return "invalid_fields", nil, nil
	}
	if !detail.CandidateFieldsValid {
		return "invalid_fields", nil, nil
	}
	if creatorAccount == "" {
		return "account_unverified", nil, nil
	}
	if len(detail.Candidates) > 16 {
		return "invalid_fields", nil, nil
	}
	seen := make(map[string]string, len(detail.Candidates))
	for _, candidate := range detail.Candidates {
		if !ValidCandidate(candidate) {
			return "invalid_fields", nil, nil
		}
		if prior, exists := seen[candidate.Path]; exists && prior != candidate.ID {
			return "conflict", nil, nil
		}
		seen[candidate.Path] = candidate.ID
	}
	for _, listed := range item.Candidates {
		if detailed, exists := seen[listed.Path]; exists && detailed != listed.ID {
			return "conflict", nil, nil
		}
	}
	if len(seen) == 0 {
		return "observed_no_candidates", nil, nil
	}
	return "observed_candidate", seen, nil
}
