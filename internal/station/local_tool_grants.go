package station

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/websession"
)

// localToolGrants records the owner's general-purpose capability groups.
type localToolGrants struct {
	Revision  uint64             `json:"revision"`
	Files     bool               `json:"files"`
	Process   bool               `json:"process"`
	Documents bool               `json:"documents"`
	Media     bool               `json:"media"`
	Sources   []localSourceGrant `json:"sources,omitempty"`
}

func (g localToolGrants) equal(other localToolGrants) bool { return reflect.DeepEqual(g, other) }

// defaultLocalToolGrants keeps the capabilities an existing home already had:
// turning them off by default would silently remove work the owner relies on.
// File and process calls also recheck the persisted snapshot within a turn.
func defaultLocalToolGrants() localToolGrants {
	return localToolGrants{Files: true, Process: true, Documents: true, Media: true}
}

var errLocalToolGrantsRevision = errors.New("工具授权已更新，请刷新后再保存")

type localToolGrantsStore struct {
	path string
	mu   sync.Mutex
}

func newLocalToolGrantsStore(dir string) *localToolGrantsStore {
	return &localToolGrantsStore{path: filepath.Join(stationAuthorityDir(dir), "tool-grants.json")}
}

func (s *localToolGrantsStore) View() localToolGrants {
	value, _ := s.load()
	return value
}

func (s *localToolGrantsStore) load() (localToolGrants, error) {
	if s == nil {
		return defaultLocalToolGrants(), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked()
}

func (s *localToolGrantsStore) readLocked() (localToolGrants, error) {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return defaultLocalToolGrants(), nil
	}
	var value localToolGrants
	if err != nil || json.Unmarshal(raw, &value) != nil || value.Revision == 0 || !validSourceGrants(value.Sources) {
		return localToolGrants{}, errors.New("能力授权记录不可读，已保留原文件")
	}
	return value, nil
}

// Save applies a compare-and-swap on Revision so two open windows cannot
// silently overwrite each other's grants.
func (s *localToolGrantsStore) Save(input localToolGrants) (localToolGrants, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.readLocked()
	if err != nil {
		return current, err
	}
	if input.Revision != current.Revision {
		return current, errLocalToolGrantsRevision
	}
	if !validSourceGrants(input.Sources) {
		return current, errSourceGrant
	}
	next := input
	// Only the server can date new source grants. Old messages cannot
	// acquire permission by reusing the timestamp of a revoked consent.
	next.Sources = slices.Clone(input.Sources)
	for i, g := range next.Sources {
		if g.Scope == "wechat" && !slices.Contains(current.Sources, g) {
			next.Sources[i].Since = time.Now().UTC().Format(time.RFC3339Nano)
		}
	}
	if len(next.Sources) == 0 {
		next.Sources = nil
	}
	next.Revision = current.Revision + 1
	raw, err := json.Marshal(next)
	if err != nil {
		return current, err
	}
	return next, hostfile.WritePrivate(s.path, raw)
}

func (h *localChatService) toolGrantsRoutes(owner *websession.Store, mux *http.ServeMux) {
	serve := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodGet:
			value, err := h.grants.load()
			if err != nil {
				websession.Fail(w, http.StatusInternalServerError, err.Error())
				return
			}
			websession.Respond(w, http.StatusOK, value)
		case http.MethodPut:
			var in localToolGrants
			if !websession.Decode(w, r, &in) {
				return
			}
			if err := h.validateNewSources(r.Context(), in); err != nil {
				websession.Fail(w, http.StatusConflict, err.Error())
				return
			}
			next, err := h.grants.Save(in)
			if err != nil {
				if errors.Is(err, errLocalToolGrantsRevision) {
					websession.Fail(w, http.StatusConflict, err.Error())
					return
				}
				logFailure("工具授权保存", err)
				websession.Fail(w, http.StatusInternalServerError, failureMessage(err, "工具授权未能保存，请稍后重试"))
				return
			}
			websession.Respond(w, http.StatusOK, next)
		default:
			websession.Fail(w, http.StatusMethodNotAllowed, "不支持的请求方式")
		}
	}
	mux.HandleFunc("GET /api/local/tool-grants/wechat", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		websession.Respond(w, http.StatusOK, map[string]any{"targets": h.wechatSourceTargets()})
	}))
	mux.HandleFunc("GET /api/local/tool-grants", owner.Protect(serve))
	mux.HandleFunc("PUT /api/local/tool-grants", owner.Protect(serve))
}
