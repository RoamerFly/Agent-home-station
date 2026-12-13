package douyin

import (
	"sort"
	"strings"

	"wechat-bot/internal/stationbrowser"
)

// Notice holds only the candidate paths needed to select a read-only probe.
// Never persist an author UID, response body or rendered notification text.
type Notice struct {
	NoticeID, WorkID, DetailStatus string
	Type                           int
	Candidates, DetailCandidates   []stationbrowser.DouyinNoticeCandidate
}

func RelationCandidates(round Notice) ([]stationbrowser.DouyinNoticeCandidate, string, bool) {
	if round.DetailStatus == "observed_candidate" {
		for _, listed := range round.Candidates {
			for _, detailed := range round.DetailCandidates {
				if listed.Path == detailed.Path && listed.ID != detailed.ID {
					return nil, "", false
				}
			}
		}
		return round.DetailCandidates, "notice_detail", true
	}
	if (round.DetailStatus != "not_observed" && round.DetailStatus != "partial") || round.Type != 31 ||
		!validID(round.NoticeID) {
		return nil, "", false
	}
	targets := 0
	seenPaths := make(map[string]struct{}, len(round.Candidates))
	for _, candidate := range round.Candidates {
		if !ValidCandidate(candidate) {
			return nil, "", false
		}
		if _, duplicate := seenPaths[candidate.Path]; duplicate {
			return nil, "", false
		}
		seenPaths[candidate.Path] = struct{}{}
		switch candidate.Path {
		case "comment.comment.cid":
			targets++
		case "comment.parent_id":
		default:
			return nil, "", false
		}
	}
	if targets != 1 {
		return nil, "", false
	}
	return round.Candidates, "notice_list", true
}

func NewNotice(n stationbrowser.DouyinNotice, details []stationbrowser.DouyinNoticeDetail, progress, owner string) Notice {
	r := Notice{NoticeID: n.ID, WorkID: n.WorkID, Type: n.Type, DetailStatus: "invalid_fields"}
	if !validID(n.ID) || !validID(n.WorkID) || len(n.Candidates) > 16 {
		return r
	}
	status := progress
	if status == "" {
		status = "not_observed"
	}
	var candidates []stationbrowser.DouyinNoticeCandidate
	switch len(details) {
	case 0:
		if status != "not_observed" && status != "partial" {
			return r
		}
	case 1:
		var fields map[string]string
		status, fields, _ = NormalizeDetail(n, details[0], owner)
		for path, id := range fields {
			candidates = append(candidates, stationbrowser.DouyinNoticeCandidate{Path: path, ID: id})
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].Path < candidates[j].Path })
	default:
		r.DetailStatus = "conflict"
		return r
	}
	// Keep only the routing fields. Never loosen the narrow list-only
	// policy by silently dropping an unexpected field from such a list.
	for idx, group := range [][]stationbrowser.DouyinNoticeCandidate{n.Candidates, candidates} {
		seen := map[string]bool{}
		for _, c := range group {
			if !ValidCandidate(c) || seen[c.Path] {
				return Notice{DetailStatus: "invalid_fields"}
			}
			seen[c.Path] = true
			if strings.HasSuffix(c.Path, ".uid") {
				if status != "observed_candidate" {
					return Notice{DetailStatus: "invalid_fields"}
				}
				continue
			}
			if idx == 0 {
				r.Candidates = append(r.Candidates, c)
			} else {
				r.DetailCandidates = append(r.DetailCandidates, c)
			}
		}
	}
	r.DetailStatus = status
	return r
}

type Probe struct {
	Target, Root, Parent string
	Policy               Proof
}

func (n Notice) Probe() (Probe, bool) {
	candidates, source, ok := RelationCandidates(n)
	if !ok || !validID(n.WorkID) || !validID(n.NoticeID) {
		return Probe{}, false
	}
	p := Proof{NoticeID: n.NoticeID, NoticeType: n.Type, NoticeWorkID: n.WorkID, WorkID: n.WorkID, DetailStatus: n.DetailStatus, CandidateSource: source, Candidates: candidates}
	var target, root, parent string
	for idx, group := range [][]stationbrowser.DouyinNoticeCandidate{candidates, n.Candidates} {
		for _, c := range group {
			if !ValidCandidate(c) {
				return Probe{}, false
			}
			switch {
			case TargetPath(c.Path):
				if target != "" && target != c.ID {
					return Probe{}, false
				}
				target = c.ID
				if p.TargetPath == "" {
					p.TargetPath = c.Path
				}
			case RootPath(c.Path):
				if root != "" && root != c.ID {
					return Probe{}, false
				}
				root = c.ID
				if idx == 0 && p.RootPath == "" {
					p.RootPath = c.Path
				}
			case strings.HasSuffix(c.Path, "reply_to_reply_id"):
				if parent != "" && parent != c.ID {
					return Probe{}, false
				}
				parent = c.ID
			default:
				return Probe{}, false
			}
		}
	}
	if target == "" || target == root || target == parent {
		return Probe{}, false
	}
	if p.RootPath != "" {
		p.RootCandidateID = root
	}
	if source == "notice_detail" {
		p.DetailID, p.DetailWorkID, p.DetailCID = n.NoticeID, n.WorkID, target
	}
	p.Target.CID = target
	if !verifiedCandidate(p) {
		return Probe{}, false
	}
	return Probe{target, root, parent, p}, true
}
