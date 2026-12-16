package assistant

import (
	"errors"

	"wechat-bot/internal/workbench/bilibili"
)

// Keep reply receipts in the existing journal format. Likes have their own
// field, so even an older reader cannot interpret a like as a sent reply.
func (it deliveryItem) status() string {
	if it.Like != "" {
		return it.Like
	}
	return it.State
}

func (it *deliveryItem) result(out bilibili.Outcome) {
	if it.Like != "" {
		it.Like, out.State = out.State, ""
	}
	it.Outcome = out
}

type reactionHistory struct {
	liked     bool
	checked   int64
	uncertain bool
}

// Rounds are newest first. Only a definitive result or an outstanding
// submission supersedes the previous state. A cancellation does not.
func (b deliveryBook) reactions(work string) map[string]reactionHistory {
	states := map[string]reactionHistory{}
	for _, r := range b.Rounds {
		if r.Work != work || r.Operation == "" {
			continue
		}
		for _, it := range r.Items {
			if _, ok := states[it.ID]; ok {
				continue
			}
			switch it.Like {
			case "accepted", "matched", "uncertain":
				states[it.ID] = reactionHistory{r.Operation == bilibili.Like, r.Checked, it.Like == "uncertain"}
			}
		}
	}
	return states
}

// Overlay only receipts from this exact snapshot. A successful explicit
// refresh supersedes them, even when another device changed a like.
func (s *Store) ApplyLikes(mid, work string, snap *bilibili.Snapshot) error {
	q := reviewRequest{Account: mid, Work: work}
	var b deliveryBook
	if err := s.record(q.journal(), &b, nil); err != nil {
		return err
	}
	snap.Liked, snap.Unliked = map[string]bool{}, map[string]bool{}
	for id, state := range b.reactions(work) {
		if state.checked != snap.Checked || state.uncertain {
			continue
		}
		if state.liked {
			snap.Liked[id] = true
		} else {
			snap.Unliked[id] = true
		}
	}
	return nil
}

var errNoLikes = errors.New("没有可批量点赞的评论。已跳过含图、过滤词命中、本人、已点赞、手动取消和状态不明的评论。")

func (b deliveryBook) planReactions(in deliveryRequest, set bilibili.ReviewSet) ([]deliveryItem, error) {
	var items []deliveryItem
	if len(in.Drafts) != 0 || in.Operation != bilibili.Like && in.Operation != bilibili.Unlike {
		return nil, errApproval
	}
	batch := in.Comment == ""
	if batch && in.Operation != bilibili.Like {
		return nil, errApproval
	}
	history := b.reactions(in.Work)
	for _, t := range set.Reactions {
		if !batch && t.ID != in.Comment {
			continue
		}
		if t.Missing && in.Operation == bilibili.Like {
			if batch {
				continue
			}
			return nil, errPictureMissing
		}
		h, ok := history[t.ID]
		shared := b.shared.Get(in.Work, t.ID)
		if shared.Like != "" {
			if shared.Like == "uncertain" && set.Checked <= shared.LikeAt {
				if !batch {
					return nil, errors.New("上次操作的结果待核对，请先刷新评论")
				}
				continue
			}
			if batch && (shared.Like == "manual_unliked" || shared.Like == "accepted") {
				continue
			}
			if shared.Like != "uncertain" {
				ok = false
			}
		}
		if ok && h.uncertain && h.checked == set.Checked {
			if !batch {
				return nil, errors.New("上次操作的结果待核对，请先刷新评论")
			}
			continue
		}
		// Never restore an explicitly removed like through the bulk action.
		if batch && (t.Own || ok && !h.liked) {
			continue
		}
		if t.Liked == (in.Operation == bilibili.Like) {
			continue
		}
		items = append(items, deliveryItem{reviewRow: reviewRow{ReviewTarget: t.ReviewTarget}, Like: "queued"})
	}
	if len(items) == 0 {
		if batch {
			return nil, errNoLikes
		}
		return nil, errors.New("评论或点赞状态已变化，或平台未提供明确状态，请刷新评论核对")
	}
	return items, nil
}
