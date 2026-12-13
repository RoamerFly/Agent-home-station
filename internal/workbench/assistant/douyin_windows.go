package assistant

import (
	"context"
	"net/http"
	"strings"
	"time"

	"wechat-bot/internal/workbench/reviewdata"
	"wechat-bot/internal/workbenchlink"
)

type douyinLibrary interface {
	ReviewLibrary
	CanReply(owner, login string) bool
	CanLike(owner, login string) bool
	LikeReview(context.Context, string, string, string) (reviewdata.ReviewSet, map[string]int, error)
	SubmitReviewedLike(context.Context, string, string, string, reviewdata.ReviewTarget, func(context.Context) error) (string, error)
	SubmitReviewed(context.Context, string, string, string, reviewdata.ReviewTarget, string, func(context.Context) error) (string, string, error)
	chatLibrary
	Active() (string, error)
	ChatOwner(login string) (string, error)
	ResolveDraft(revision, work, root, id string) (string, workbenchlink.Comment, error)
}

// DouyinSavedDraft is called under the library's account guard. Avoid
// reentering ActiveAccount while checking the saved revision at submit time.
func (s *Store) DouyinSavedDraft(account, work, id, revision string) (string, error) {
	t := Target{Scope: "account", Account: account, Work: work, ID: id}
	var d Draft
	if s.app != "douyin" || account == "" || revision == "" {
		return "", errConflict
	}
	if err := s.record("draft-"+t.digest()+".bin", &d, nil); err != nil {
		return "", err
	}
	if d.Revision != revision || strings.TrimSpace(d.Text) == "" {
		return "", errConflict
	}
	return d.Text, nil
}

type douyinComment struct{ Login, Work, Root, ID string }

func (q douyinComment) resolve(lib douyinLibrary) (Target, prompt, error) {
	account, p, err := lib.ResolveDraft(q.Login, q.Work, q.Root, q.ID)
	if err != nil || account == "" {
		return Target{}, prompt{}, errChanged
	}
	return Target{Scope: "account", Account: account, Work: q.Work, ID: q.ID}, p, nil
}

func (s *Store) RegisterDouyin(lifetime context.Context, mux *http.ServeMux, lib douyinLibrary) {
	if s.app != "douyin" {
		panic("wrong assistant for douyin")
	}
	s.registerSettings(mux)
	s.registerChat(lifetime, mux, lib)
	s.registerDouyinReview(lifetime, mux, lib)
	mux.HandleFunc("POST /api/usage", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Login string }
		if !readRequest(r, &q) {
			http.Error(w, "请核对账号", 400)
			return
		}
		owner, e := lib.ChatOwner(q.Login)
		if e != nil {
			respond(w, nil, errChanged)
			return
		}
		rows, e := s.generations(nil)
		if e != nil {
			respond(w, nil, e)
			return
		}
		// Return only usage fields. Account, role and link identifiers stay private.
		type usage struct {
			Source  string              `json:"source"`
			Started time.Time           `json:"started"`
			Work    string              `json:"work"`
			Meter   workbenchlink.Meter `json:"meter"`
		}
		comments, _ := lib.Active()
		visible := []usage{}
		for _, row := range rows {
			if row.Application == s.app && row.Target.Account == owner && (row.Target.Scope == "chat" || owner != "" && owner == comments && row.Target.Scope == "account") {
				m := row.Meter
				m.PersonaVersion, m.StationRevision = "", ""
				visible = append(visible, usage{row.Source, row.Started, row.Target.Work, m})
			}
		}
		if !lib.ChatAccount(owner, q.Login) {
			respond(w, nil, errChanged)
			return
		}
		respond(w, visible, nil)
	})
	mux.HandleFunc("POST /api/draft", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Target douyinComment
			Save   *Draft
		}
		if !readRequest(r, &in) {
			http.Error(w, "请重新选择评论", 400)
			return
		}
		t, p, e := in.Target.resolve(lib)
		if e != nil {
			respond(w, nil, e)
			return
		}
		d, e := s.draft(t, in.Save)
		if v, current, err := in.Target.resolve(lib); err != nil || v != t || current != p {
			respond(w, nil, errChanged)
			return
		}
		respond(w, d, e)
	})
	mux.HandleFunc("POST /api/generate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Target   douyinComment
			Revision string
			Comment  prompt
		}
		if !readRequest(r, &in) || strings.TrimSpace(in.Comment.Message) == "" {
			http.Error(w, "请选择有文字内容的评论", 400)
			return
		}
		t, p, e := in.Target.resolve(lib)
		if e != nil || p != in.Comment {
			respond(w, nil, errChanged)
			return
		}
		guard := func(ctx context.Context) error {
			if v, current, err := in.Target.resolve(lib); err != nil || v != t || current != p {
				return errChanged
			}
			return ctx.Err()
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		result, e := s.generate(ctx, generateRequest{Target: t, Revision: in.Revision, Comment: p, guard: guard})
		respond(w, result, e)
	})
}
