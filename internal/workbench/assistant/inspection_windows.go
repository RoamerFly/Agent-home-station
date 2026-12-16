package assistant

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"wechat-bot/internal/workbench/bilibili"
)

type interactionReader interface {
	CurrentLogin(string, string) bool
	InspectInteraction(context.Context, bilibili.Submission) (string, error)
}

type interactionCheck struct {
	Time   time.Time `json:"time"`
	Source string    `json:"source"`
	Text   string    `json:"text"`
}

type inspectionRequest struct {
	Action  string `json:"action"`
	Account string `json:"account"`
	Login   string `json:"login"`
	Round   string `json:"round"`
	Work    string `json:"work"`
	ID      string `json:"id"`
	Note    string `json:"note"`
	Count   int    `json:"count"`
}

func (s *reviewer) registerInteractionChecks(mux *http.ServeMux, lib interactionReader) {
	mux.HandleFunc("POST /api/interaction-check", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		var q inspectionRequest
		if !readRequest(r, &q) {
			respond(w, nil, errApproval)
			return
		}
		result, err := s.inspectInteraction(r.Context(), lib, q)
		respond(w, result, err)
	})
}

func (q inspectionRequest) find(b *deliveryBook) (*deliveryRound, *deliveryItem, error) {
	for i := range b.Rounds {
		r := &b.Rounds[i]
		if r.ID != q.Round || r.Work != q.Work || r.State == "running" {
			continue
		}
		for j := range r.Items {
			it := &r.Items[j]
			if it.ID != q.ID || it.status() != "uncertain" {
				continue
			}
			if len(it.Checks) != q.Count {
				return nil, nil, errConflict
			}
			return r, it, nil
		}
	}
	return nil, nil, errors.New("未找到可核对的互动记录，请刷新执行回合")
}

// Append evidence without changing the original receipt, dispatch state,
// shared deduplication history, or the live comment cache. Do not hold the
// journal lock during platform reads. Recheck the login and version on save.
func (s *reviewer) inspectInteraction(ctx context.Context, lib interactionReader, q inspectionRequest) (interactionCheck, error) {
	var result interactionCheck
	if !commentID.MatchString(q.Account) || q.Login == "" || q.Round == "" || q.ID == "" || (!workID.MatchString(q.Work) && bilibili.DynamicID(q.Work) == "") || !lib.CurrentLogin(q.Account, q.Login) {
		return result, errApproval
	}
	journal := (reviewRequest{Account: q.Account}).journal()
	var b deliveryBook
	if err := s.record(journal, &b, nil); err != nil {
		return result, err
	}
	r, it, err := q.find(&b)
	if err != nil {
		return result, err
	}
	switch q.Action {
	case "observe":
		if q.Note != "" {
			return result, errApproval
		}
		result.Source = "platform"
		result.Text, err = lib.InspectInteraction(ctx, bilibili.Submission{
			MID: q.Account, Login: q.Login, Work: r.Work, Operation: r.Operation, AID: r.AreaID, AreaType: r.AreaType,
			ID: it.ID, Root: it.Root, Identity: it.Identity, Text: it.Draft,
		})
		if err != nil {
			return interactionCheck{}, err
		}
	case "note":
		result.Source = "owner"
		result.Text = strings.TrimSpace(q.Note)
		if result.Text == "" {
			return interactionCheck{}, errors.New("请填写核对备注")
		}
	default:
		return result, errApproval
	}
	result.Time = time.Now().UTC()
	var current deliveryBook
	err = s.record(journal, &current, func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !lib.CurrentLogin(q.Account, q.Login) {
			return errApproval
		}
		_, entry, e := q.find(&current)
		if e != nil {
			return e
		}
		entry.Checks = append(entry.Checks, result)
		return nil
	})
	if err != nil {
		return interactionCheck{}, err
	}
	if !lib.CurrentLogin(q.Account, q.Login) {
		return interactionCheck{}, errApproval
	}
	return result, nil
}
