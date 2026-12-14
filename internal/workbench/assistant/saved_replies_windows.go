package assistant

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"wechat-bot/internal/workspacefs"
)

type draftLibrary interface {
	ChatAccount(string, string) bool
	CachedCommentIDs(context.Context, string, string, func(string, string)) error
}

type savedDraft struct {
	Target  Target    `json:"target"`
	Text    string    `json:"text"`
	Updated time.Time `json:"updated"`
}
type draftPage struct {
	Items []savedDraft `json:"items"`
	Next  string       `json:"next,omitempty"`
}

func draftIndex(account string) string {
	return "replies-" + (Target{Scope: "account", Account: account}).digest() + ".bin"
}

// Record only the target, before writing the versioned draft. A failed save
// cannot create a visible draft because the list reads the actual file.
func (s *Store) rememberDraft(target Target) error {
	var refs map[string]Target
	return s.record(draftIndex(target.Account), &refs, func() error {
		if refs == nil {
			refs = make(map[string]Target)
		}
		refs[target.digest()] = target
		return nil
	})
}

func (s *reviewer) registerSavedDrafts(mux *http.ServeMux, lib draftLibrary) {
	mux.HandleFunc("POST /api/saved-replies", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var q struct {
			Account, Login, After string
			Locate                *Target
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !readRequest(r, &q) || q.After != "" && !sessionDigest.MatchString(q.After) {
			respond(w, nil, errConflict)
			return
		}
		if q.Locate != nil {
			t := *q.Locate
			source, ok := lib.(interface {
				CommentRoot(context.Context, string, string, string, string) (string, error)
			})
			if !ok || q.After != "" || t.Scope != "account" || !t.validDraft() || t.Account != q.Account || !lib.ChatAccount(q.Account, q.Login) {
				respond(w, nil, errChatChanged)
				return
			}
			draft, err := s.draft(t, nil)
			if err != nil || strings.TrimSpace(draft.Text) == "" {
				respond(w, nil, errConflict)
				return
			}
			root, err := source.CommentRoot(r.Context(), q.Account, q.Login, t.Work, t.ID)
			if !lib.ChatAccount(q.Account, q.Login) {
				err = errChatChanged
			}
			respond(w, map[string]string{"root": root}, err)
			return
		}
		out, e := s.savedDrafts(r.Context(), lib, q.Account, q.Login, q.After)
		respond(w, out, e)
	})
}

// Before the index was introduced the filename was a one-way digest of
// the target. Derive candidates only within the current owner's own records.
func (s *reviewer) savedDrafts(ctx context.Context, lib draftLibrary, mid, login, after string) (draftPage, error) {
	var out draftPage
	if !lib.ChatAccount(mid, login) {
		return out, errChatChanged
	}
	root, e := workspacefs.EnsurePath(s.dir)
	if e != nil {
		return out, errStorage
	}
	defer root.Close()
	dir, e := root.Open(".")
	if e != nil {
		return out, errStorage
	}
	files, e := dir.ReadDir(-1)
	dir.Close()
	if e != nil {
		return out, errStorage
	}
	existing := make(map[string]bool)
	for _, f := range files {
		name := f.Name()
		if strings.HasPrefix(name, "draft-") && strings.HasSuffix(name, ".bin") {
			existing[strings.TrimSuffix(strings.TrimPrefix(name, "draft-"), ".bin")] = true
		}
	}
	var refs map[string]Target
	if e = s.record(draftIndex(mid), &refs, nil); e != nil {
		return out, e
	}
	if refs == nil {
		refs = make(map[string]Target)
	}
	include := func(t Target) {
		if t.Account == mid && t.validDraft() {
			key := t.digest()
			if existing[key] {
				refs[key] = t
			}
		}
	}
	tasks, e := s.generations(nil)
	if e != nil {
		return out, e
	}
	for _, g := range tasks {
		if g.Application == s.app {
			include(g.Target)
		}
	}
	if mid != "" {
		add := func(work, id string) { include(Target{Scope: "account", Account: mid, Work: work, ID: id}) }
		var book deliveryBook
		if e = s.record((reviewRequest{Account: mid}).journal(), &book, nil); e != nil {
			return out, e
		}
		for _, round := range book.Rounds {
			if !round.Danmaku {
				for _, item := range round.Items {
					add(round.Work, item.ID)
				}
			}
		}
		// Only scan comment snapshots if at least one unindexed draft remains.
		for key := range existing {
			if _, ok := refs[key]; !ok {
				if e = lib.CachedCommentIDs(ctx, mid, login, add); e != nil {
					return out, e
				}
				break
			}
		}
	}
	type candidate struct {
		key string
		at  time.Time
	}
	var all []candidate
	for key, t := range refs {
		if t.Account != mid || !t.validDraft() || t.digest() != key || !existing[key] {
			continue
		}
		st, e := root.Lstat("draft-" + key + ".bin")
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || !st.Mode().IsRegular() {
			return out, errStorage
		}
		all = append(all, candidate{key, st.ModTime()})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].at.Equal(all[j].at) {
			return all[i].key < all[j].key
		}
		return all[i].at.After(all[j].at)
	})
	waiting := after != ""
	for _, f := range all {
		if ctx.Err() != nil {
			return draftPage{}, ctx.Err()
		}
		if waiting {
			waiting = after != f.key
			continue
		}
		t := refs[f.key]
		d, e := s.draft(t, nil)
		if e != nil {
			return draftPage{}, e
		}
		if strings.TrimSpace(d.Text) == "" {
			continue
		}
		if len(out.Items) == 20 {
			out.Next = out.Items[len(out.Items)-1].Target.digest()
			break
		}
		out.Items = append(out.Items, savedDraft{t, d.Text, f.at})
	}
	if waiting || !lib.ChatAccount(mid, login) {
		return draftPage{}, errChatChanged
	}
	return out, nil
}
