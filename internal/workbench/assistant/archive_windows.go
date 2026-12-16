package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"time"

	"wechat-bot/internal/workspacefs"
)

// Keep the exact pre-archive key so locally verifiable older threads remain
// accessible. Never accept a filename or a past login supplied by the browser.
func chatScope(app, account, login, source, revision string, pin chatPin, cache bool) string {
	b, _ := json.Marshal([]any{app, account, login, source, revision, pin.Station, pin.Persona, cache})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

type archiveRequest struct {
	Account string `json:"account"`
	Login   string `json:"login"`
	Session string `json:"session"`
	After   string `json:"after"`
	Cursor  int    `json:"cursor"`
}
type archivedSession struct {
	External bool      `json:"external,omitempty"`
	ID       string    `json:"id"`
	Source   string    `json:"source"`
	Model    string    `json:"model"`
	Inherit  bool      `json:"inherit"`
	Cache    bool      `json:"read_cache"`
	Project  bool      `json:"project,omitempty"`
	Comfy    bool      `json:"comfy,omitempty"`
	Public   bool      `json:"public,omitempty"`
	Updated  time.Time `json:"updated"`
}
type archivePage struct {
	Sessions []archivedSession `json:"sessions,omitempty"`
	Next     string            `json:"next,omitempty"`
	Session  *archivedSession  `json:"session,omitempty"`
	Items    []chatLine        `json:"items,omitempty"`
	Cursor   int               `json:"next_cursor,omitempty"`
}

var sessionDigest = regexp.MustCompile("^[0-9a-f]{64}$")

func (s *Store) registerArchive(mux *http.ServeMux, lib chatLibrary) {
	mux.HandleFunc("POST /api/chat-archive", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var q archiveRequest
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !readRequest(r, &q) || q.Cursor < 0 || q.Session != "" && q.After != "" || q.Session == "" && q.Cursor != 0 {
			respond(w, nil, errConflict)
			return
		}
		owner, err := resolveChatOwner(lib, q.Account, q.Login)
		if err != nil {
			respond(w, nil, err)
			return
		}
		q.Account = owner
		out, e := s.archive(r.Context(), lib, q)
		respond(w, out, e)
	})
}

// Owner-only local reads. Do not use chatIdentity, request model access,
// restore old prompts or change the active context when opening the archive.
func (s *Store) archive(ctx context.Context, lib chatLibrary, q archiveRequest) (archivePage, error) {
	var out archivePage
	if !lib.ChatAccount(q.Account, q.Login) {
		return out, errChatChanged
	}
	tasks, e := s.generations(nil)
	if e != nil {
		return out, e
	}
	root, e := workspacefs.OpenPath(s.dir)
	if e != nil {
		return out, errStorage
	}
	defer root.Close()
	seen := map[string]bool{}
	waiting := q.After != ""
	for _, g := range tasks {
		if ctx.Err() != nil {
			return archivePage{}, ctx.Err()
		}
		if g.Application != s.app || g.Target.Scope != "chat" || g.Target.Account != q.Account || g.State != "generated" {
			continue
		}
		modes := []bool{g.ChatCache}
		if g.ChatSession == "" {
			// Legacy receipts did not store the cache permission. Resolve only files
			// whose digest matches this login and all recorded model/persona versions.
			modes = []bool{false, true}
		}
		for _, cache := range modes {
			id := g.ChatSession
			if id == "" {
				id = chatScope(s.app, q.Account, q.Login, g.Source, g.Revision, chatPin{g.Meter.StationRevision, g.Meter.PersonaVersion}, cache)
			}
			if seen[id] || !sessionDigest.MatchString(id) || q.Session != "" && q.Session != id {
				continue
			}
			seen[id] = true
			name := "chat-" + id + ".bin"
			st, e := root.Lstat(name)
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil || !st.Mode().IsRegular() {
				return archivePage{}, errStorage
			}
			if waiting {
				waiting = id != q.After
				continue
			}
			item := archivedSession{ID: id, Source: g.Source, Model: g.Model, Inherit: g.Source == "station" && g.Inherit, Cache: cache, Project: g.ChatProject, Public: g.ChatPublic, External: g.ChatExternal, Comfy: g.ChatComfy, Updated: g.Started}
			if q.Session != "" {
				var lines []chatLine
				if e = s.record(name, &lines, nil); e != nil {
					return archivePage{}, e
				}
				end := len(lines)
				if q.Cursor > 0 {
					if q.Cursor > end || q.Cursor%2 != 0 {
						return archivePage{}, errConflict
					}
					end = q.Cursor
				}
				out.Session = &item
				out.Cursor = max(0, end-50)
				out.Items = lines[out.Cursor:end]
				if len(out.Items) > 0 {
					out.Session.Updated = lines[len(lines)-1].Time
				}
				break
			}
			if len(out.Sessions) == 20 {
				out.Next = out.Sessions[len(out.Sessions)-1].ID
				break
			}
			out.Sessions = append(out.Sessions, item)
		}
		if out.Next != "" || out.Session != nil {
			break
		}
	}
	if waiting || q.Session != "" && out.Session == nil {
		return archivePage{}, errConflict
	}
	if !lib.ChatAccount(q.Account, q.Login) {
		return archivePage{}, errChatChanged
	}
	return out, nil
}
