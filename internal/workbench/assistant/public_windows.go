package assistant

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"wechat-bot/internal/externalbridge"
	"wechat-bot/internal/publicbridge"
)

type publicRequest struct {
	Config    string               `json:"config,omitempty"`
	Review    string               `json:"review,omitempty"`
	Server    string               `json:"server,omitempty"`
	Selected  []string             `json:"selected,omitempty"`
	Action    string               `json:"action"`
	Account   string               `json:"account"`
	Login     string               `json:"login"`
	Revision  string               `json:"revision"`
	ReadCache bool                 `json:"read_cache"`
	Project   string               `json:"project,omitempty"`
	Scope     string               `json:"scope"`
	Public    string               `json:"public,omitempty"`
	Readers   publicbridge.Readers `json:"readers,omitempty"`
}

// Only this running application can activate a public session. Its history
// remains readable in the archive, but never grants network access.
type publicGrant struct {
	id, base, scope string
	readers         publicbridge.Readers
	external        *externalbridge.Grant
}

func (s *Store) registerPublic(mux *http.ServeMux, lib chatLibrary) {
	mux.HandleFunc("POST /api/chat/public", func(w http.ResponseWriter, r *http.Request) {
		var q publicRequest
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		if !readRequest(r, &q) {
			http.Error(w, "联网授权参数无效", 400)
			return
		}
		result, err := s.publicAction(r.Context(), lib, q)
		respond(w, result, err)
	})
}

func (s *Store) publicAction(ctx context.Context, lib chatLibrary, q publicRequest) (any, error) {
	if q.Action == "revoke" {
		g := s.public.Load()
		if g != nil && g.id == q.Public {
			s.public.CompareAndSwap(g, nil)
		}
		return map[string]bool{"closed": true}, nil
	}
	if q.Action != "inspect" && q.Action != "grant" && q.Action != "external-inspect" && q.Action != "external-page" && q.Action != "external-grant" {
		return nil, errConflict
	}
	account, e := resolveChatOwner(lib, q.Account, q.Login)
	if e != nil || account == "" && (q.ReadCache || q.Project != "") {
		return nil, errChatChanged
	}
	page, e := s.chat(ctx, lib, chatRequest{Action: "history", Account: account, Login: q.Login, Revision: q.Revision, Project: q.Project, ReadCache: q.ReadCache})
	if e != nil || page.Scope != q.Scope || q.Public != "" {
		return nil, errChatChanged
	}
	if q.Action != "inspect" && q.Action != "grant" {
		return s.externalAction(ctx, lib, q, page)
	}
	available, e := publicbridge.Discover(s.ProjectTools)
	if e != nil || available.Web.Descriptor == "" && available.Share.Descriptor == "" {
		return nil, errNoReader
	}
	if q.Action == "inspect" {
		return available, nil
	}
	if !q.Readers.Matches(available) || ctx.Err() != nil {
		return nil, publicbridge.ErrAccess
	}
	g := &publicGrant{id: rand.Text(), base: page.Scope, readers: q.Readers}
	g.scope = fmt.Sprintf("%x", sha256.Sum256([]byte(g.base+":public:"+g.id)))
	s.public.Store(g)
	return map[string]string{"public": g.id}, nil
}

var errNoReader = errors.New("请将网络搜索 web-search 或分享读取 share-reader 完整解压到 publictools，确认已启用且没有重复版本")

func (s *Store) publicSession(scope, id string) (*publicGrant, string, error) {
	if id == "" {
		return nil, scope, nil
	}
	g := s.public.Load()
	if g == nil || g.id != id || g.base != scope {
		return nil, "", publicbridge.ErrAccess
	}
	if g.external != nil {
		if e := g.external.CheckSession(s.ProjectTools); e != nil {
			return nil, "", e
		}
		return g, g.scope, nil
	}
	current, e := publicbridge.Discover(s.ProjectTools)
	if e != nil || !g.readers.Matches(current) {
		return nil, "", publicbridge.ErrAccess
	}
	return g, g.scope, nil
}

func (s *Store) publicCall(ctx context.Context, q chatRequest, pin chatPin, cfg settings, ordinal int, name string, args []byte, check func(context.Context) error) (string, error) {
	if q.network == nil {
		return "", publicbridge.ErrAccess
	}
	validate := func(c context.Context) error {
		if err := check(c); err != nil {
			return err
		}
		current, err := s.chatIdentity(c, cfg)
		if err != nil || current != pin {
			return errChatChanged
		}
		if x := q.network.external; x != nil {
			if name != externalbridge.Name {
				return externalbridge.ErrAccess
			}
			return x.CheckSession(s.ProjectTools)
		}
		available, err := publicbridge.Discover(s.ProjectTools)
		if err != nil || !q.network.readers.Matches(available) {
			return publicbridge.ErrAccess
		}
		return check(c)
	}
	if x := q.network.external; x != nil {
		key := fmt.Sprintf("%s:%s:%d", q.network.base, q.ID, ordinal)
		return x.Invoke(ctx, s.ProjectTools, key, args, s.externalLedger(q.network.base), validate, check)
	}
	return q.network.readers.Invoke(ctx, s.ProjectTools, name, args, validate, check)
}
