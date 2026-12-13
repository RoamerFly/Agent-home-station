package douyin

import (
	"encoding/json"
	"strings"
	"testing"

	sb "wechat-bot/internal/stationbrowser"
)

func TestNoticeProbeSourcesAndConflicts(t *testing.T) {
	const nested = "comment.comment.cid"
	for _, test := range []string{"list", "detail", "unknown-time", "no-id", "other-work", "type", "duplicate", "conflict", "cross-path", "list-uid", "bad-detail", "progress", "missing"} {
		t.Run(test, func(t *testing.T) {
			n := sb.DouyinNotice{ID: "100", WorkID: "200", Type: 31, CreatedAt: 123, Candidates: []sb.DouyinNoticeCandidate{{Path: nested, ID: "500"}, {Path: "comment.parent_id", ID: "400"}}}
			d := sb.DouyinNoticeDetail{NoticeID: n.ID, WorkID: n.WorkID, NoticeType: n.Type, CreatedAt: n.CreatedAt, CandidateFieldsValid: true, Candidates: []sb.DouyinNoticeCandidate{{Path: "cid", ID: "500"}, {Path: "user.uid", ID: "99999999"}, {Path: "reply_to_reply_id", ID: "450"}}}
			details := []sb.DouyinNoticeDetail{d}
			progress := ""
			valid := false
			switch test {
			case "list":
				details = nil
				valid = true
			case "detail":
				valid = true
			case "unknown-time":
				n.CreatedAt = 0
				valid = true // read-only candidate
			case "no-id":
				n.ID = ""
			case "other-work":
				details[0].WorkID = "222"
			case "type":
				details[0].NoticeType = 11
			case "duplicate":
				details = append(details, d)
			case "conflict":
				details[0].Candidates = []sb.DouyinNoticeCandidate{{Path: nested, ID: "999"}}
			case "cross-path":
				details[0].Candidates[0].ID = "501"
			case "list-uid":
				n.Candidates = append(n.Candidates, d.Candidates[1])
				details = nil
			case "bad-detail":
				details[0].CandidateFieldsValid = false
			case "progress":
				details = nil
				progress = "conflict"
			case "missing":
				details = nil
				n.Type = 2
			}
			ref := NewNotice(n, details, progress, "owner")
			p, ok := ref.Probe()
			if ok != valid || ok && (p.Target != "500" || p.Root != "400" || len(details) > 0 && p.Parent != "450") {
				t.Fatal(test, ref, p, ok)
			}
			raw, _ := json.Marshal(ref)
			if strings.Contains(string(raw), "99999999") {
				t.Fatal("saved numeric author")
			}
		})
	}
}
