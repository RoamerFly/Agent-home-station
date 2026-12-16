package assistant

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbench/projectbridge"
)

type comfyGrant struct {
	id, base, owner, scope string
	approved               comfybridge.Grant
}
type comfyRequest struct {
	Music                                                                     bool
	Action, Account, Login, Revision, Project, Scope, Comfy, Directory, Stamp string
	Port                                                                      uint16
	Selected                                                                  []string
	ReadCache                                                                 bool `json:"read_cache"`
}

func (s *Store) registerComfy(mux *http.ServeMux, lib chatLibrary) {
	mux.HandleFunc("POST /api/chat/comfy", func(w http.ResponseWriter, r *http.Request) {
		var q comfyRequest
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		if !readRequest(r, &q) {
			http.Error(w, "ComfyUI 授权参数无效", 400)
			return
		}
		result, err := s.comfyAction(r.Context(), lib, q)
		respond(w, result, err)
	})
}

func (s *Store) comfyAction(ctx context.Context, lib chatLibrary, q comfyRequest) (any, error) {
	if q.Action == "revoke" {
		if g := s.comfy.Load(); g != nil && g.id == q.Comfy {
			s.comfy.CompareAndSwap(g, nil)
		}
		return map[string]bool{"closed": true}, nil
	}
	owner, e := resolveChatOwner(lib, q.Account, q.Login)
	if e != nil || owner == "" && (q.ReadCache || q.Project != "") {
		return nil, errChatChanged
	}
	page, e := s.chat(ctx, lib, chatRequest{Action: "history", Account: owner, Login: q.Login, Revision: q.Revision, Project: q.Project, ReadCache: q.ReadCache, Comfy: q.Comfy})
	if e != nil || page.Scope != q.Scope {
		return nil, errChatChanged
	}
	if q.Action == "jobs" {
		g := s.comfy.Load()
		if g == nil || g.id != q.Comfy || g.scope != page.Scope {
			return nil, errChatChanged
		}
		return g.approved.Jobs(s.comfyLedger(g.owner))
	}
	if q.Comfy != "" || q.Action != "inspect" && q.Action != "grant" {
		return nil, errConflict
	}
	if q.Directory != "" && !s.separateFromProject(q.Directory) {
		return nil, comfybridge.ErrAccess
	}
	info, e := comfybridge.InspectFor(ctx, s.ProjectTools, q.Directory, q.Port, q.Music)
	if e != nil {
		return nil, e
	}
	if q.Action == "inspect" {
		return map[string]any{"info": info, "stamp": info.Stamp()}, nil
	}
	selected, e := info.Select(q.Stamp, q.Selected)
	if e != nil || ctx.Err() != nil {
		return nil, comfybridge.ErrAccess
	}
	g := &comfyGrant{id: rand.Text(), base: page.Scope, owner: page.owner, approved: selected}
	g.scope = fmt.Sprintf("%x", sha256.Sum256([]byte(g.base+":comfy:"+g.id)))
	s.comfy.Store(g)
	return map[string]string{"comfy": g.id}, nil
}

// Record updates run under the application lock. Never keep it across a
// backend request. Account, login, AI revision and persona all scope the file.
func (s *Store) comfyLedger(owner string) comfybridge.Ledger {
	return func(r *comfybridge.Record, create bool) ([]comfybridge.Record, error) {
		var rows []comfybridge.Record
		var update func() error
		if r != nil {
			update = func() error {
				for i, v := range rows {
					if v.ID != r.ID {
						continue
					}
					if create {
						return errors.New("本次提交已登记，请用 jobs 核对原任务，勿重复提交")
					}
					rows[i] = *r
					return nil
				}
				if !create {
					return errConflict
				}
				rows = append(rows, *r)
				return nil
			}
		}
		e := s.record("comfy-"+owner+".bin", &rows, update)
		return rows, e
	}
}

func (s *Store) comfyCall(ctx context.Context, q chatRequest, pin chatPin, cfg settings, ordinal int, args json.RawMessage, check func(context.Context) error) (string, error) {
	if q.local == nil {
		return "", comfybridge.ErrAccess
	}
	validate := func(c context.Context) error {
		if e := check(c); e != nil {
			return e
		}
		current, e := s.chatIdentity(c, cfg)
		if e != nil || current != pin {
			return errChatChanged
		}
		return check(c)
	}
	var save portablebridge.Save
	if g := q.grant; g.ID != "" && g.allows("server_write") {
		save = func(path string, src io.Reader, size int64, digest string) (string, error) {
			p, catalog, e := s.projectProgram()
			if e != nil || p != g.Program || !projectbridge.SeparatePackages(g.Directory, catalog) {
				return "", errProjectTool
			}
			chat := projectbridge.Chat{Rights: g.rights(), State: s.projectAccess(g).State, Authorization: g.Authorization, Program: p}
			log := func(req tooltask.Request, r *tooltask.Receipt) error { return s.logProjectChange(g, req, r) }
			return chat.CreateProduct(ctx, s.app, s.ProjectTools, catalog, q.ID, ordinal, path, src, size, digest, validate, log)
		}
	}
	key := fmt.Sprintf("%s:%s:%d", q.local.owner, q.ID, ordinal)
	var in *portablebridge.Input
	if g := q.grant; q.local.approved.Music && g.ID != "" && g.allows("server_read") {
		in = &portablebridge.Input{Access: s.projectAccess(g), Version: g.Authorization, Root: "work"}
	}
	return q.local.approved.InvokeWithInput(ctx, s.ProjectTools, key, args, s.comfyLedger(q.local.owner), validate, check, save, in)
}
