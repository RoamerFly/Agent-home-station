package assistant

import (
	"encoding/json"
	"testing"

	"wechat-bot/internal/workbench/bilibili"
)

func TestReactionJournal(t *testing.T) {
	s := New(t.TempDir(), "bilibili")
	q := reviewRequest{Account: "1", Work: "BV1DEMO00001"}
	var book deliveryBook
	if err := s.record(q.journal(), &book, func() error {
		// A receipt from 0.2.23 has no operation, checked or like fields.
		if err := json.Unmarshal([]byte(`{"rounds":[{"work":"BV1DEMO00001","items":[{"id":"11","reply":"accepted","reply_id":"100"}]}]}`), &book); err != nil {
			return err
		}
		for _, op := range []string{bilibili.Unlike, bilibili.Like} {
			r := deliveryRound{Work: q.Work, Operation: op, Checked: 1}
			for id, state := range map[string]string{"11": "accepted", "12": "uncertain", "13": "cancelled"} {
				if op == bilibili.Unlike {
					state = "accepted"
				}
				item := deliveryItem{Like: "queued"}
				item.ID = id
				item.result(bilibili.Outcome{State: state})
				r.Items = append(r.Items, item)
			}
			book.Rounds = append([]deliveryRound{r}, book.Rounds...)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var read deliveryBook
	if err := s.record(q.journal(), &read, nil); err != nil {
		t.Fatal(err)
	}
	blocked := read.blocked(q.Work)
	if !blocked["11"] || len(blocked) != 1 || read.Rounds[2].Items[0].ReplyID != "100" {
		t.Fatal("reply history changed", read)
	}
	snap := bilibili.Snapshot{Checked: 1}
	if err := s.ApplyLikes(q.Account, q.Work, &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.Liked["11"] || !snap.Unliked["13"] || snap.Liked["12"] || snap.Unliked["12"] {
		t.Fatal(snap)
	}
	snap.Checked = 2
	if err := s.ApplyLikes(q.Account, q.Work, &snap); err != nil || len(snap.Liked)+len(snap.Unliked) != 0 {
		t.Fatal("stale overlay", snap, err)
	}
	req := deliveryRequest{reviewRequest: q, Operation: bilibili.Like, Comment: "12"}
	set := bilibili.ReviewSet{Checked: 1}
	for _, id := range []string{"11", "12", "13"} {
		set.Reactions = append(set.Reactions, bilibili.ReactionTarget{ReviewTarget: bilibili.ReviewTarget{ID: id}, Liked: id == "11"})
	}
	if _, err := read.planReactions(req, set); err == nil {
		t.Fatal("uncertain replay")
	}
	req.Comment = ""
	if _, err := read.planReactions(req, set); err == nil {
		t.Fatal("manual unlike restored or ambiguous like retried")
	}
	req.Comment = "13"
	if _, err := read.planReactions(req, set); err != nil {
		t.Fatal("manual like should remain possible", err)
	}
	req.Operation, req.Comment = bilibili.Unlike, "11"
	if _, err := read.planReactions(req, set); err != nil {
		t.Fatal(err)
	}
}
