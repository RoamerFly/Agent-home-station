package assistant

import (
	"errors"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/bilicoord"
)

// Old desktop journals are ordered newest first. Copy only irreversible
// results and uncertain submissions. Never transfer drafts or start work.
func (b deliveryBook) seed(h *bilicoord.History) bool {
	changed := false
	for _, round := range b.Rounds {
		if round.State == "running" {
			continue
		}
		for _, it := range round.Items {
			var v bilicoord.State
			switch it.status() {
			case "accepted", "uncertain", "matched":
				if round.Operation == "" {
					v.Reply = it.State
				} else {
					v.LikeAt = round.Started.UnixMilli()
					v.Like = "accepted"
					if round.Operation == bilibili.Unlike {
						v.Like = "manual_unliked"
					}
					if it.Like == "uncertain" {
						v.Like = "uncertain"
					}
				}
				if h.Import(round.Work, it.ID, v) {
					changed = true
				}
			}
		}
	}
	return changed
}

func (s *reviewer) book(q reviewRequest) (deliveryBook, error) {
	b, err := s.localBook(q)
	if err != nil {
		return b, err
	}
	h, err := bilicoord.Read(s.base, q.Account)
	if err != nil {
		return b, err
	}
	if b.seed(&h) {
		account, e := bilicoord.Acquire(s.base, q.Account)
		if errors.Is(e, bilicoord.ErrBusy) {
			// The native journal remains authoritative while another worker owns
			// the account. A later read retries only the metadata import.
			b.shared = h
			return b, nil
		}
		if e != nil {
			return b, e
		}
		defer account.Close()
		if b.seed(&account.History) {
			if e = account.Save(); e != nil {
				return b, e
			}
		}
		h = account.History
	}
	b.shared = h
	return b, nil
}
