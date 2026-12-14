package admin

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"

	"wechat-bot/internal/companion"
)

// A connected worker and the management UI must share the SQLite access
// lease, including when the UI opens first or the agent is stopped.
type stationMemory struct {
	store *companion.Store
	users int
}

func (m *Manager) acquireStationMemory(dir string) (*companion.Store, func(), error) {
	m.stationMemoryMu.Lock()
	defer m.stationMemoryMu.Unlock()
	entry := m.stationStores[dir]
	if entry == nil {
		store, err := companion.NewStore(filepath.Join(dir, "companion"))
		if err != nil {
			return nil, nil, err
		}
		if m.stationStores == nil {
			m.stationStores = make(map[string]*stationMemory)
		}
		entry = &stationMemory{store: store}
		m.stationStores[dir] = entry
	}
	entry.users++
	return entry.store, func() {
		m.stationMemoryMu.Lock()
		defer m.stationMemoryMu.Unlock()
		entry.users--
		if entry.users == 0 {
			delete(m.stationStores, dir)
			if err := entry.store.Close(); err != nil {
				m.log("station_memory_close_failed")
			}
		}
	}, nil
}

type roleMemoryKey struct{}
type roleMemoryView struct {
	store  *companion.Store
	token  string
	linked bool
}

func (m *Manager) roleMemory(ctx context.Context) roleMemoryView {
	if view, ok := ctx.Value(roleMemoryKey{}).(roleMemoryView); ok {
		return view
	}
	return roleMemoryView{store: m.memory}
}

// Scope IDs identify the same contact in both databases. Bind desktop
// actions to the list that opened the inspector, even across two windows.
func (v roleMemoryView) publicID(id string) string {
	if v.token == "" {
		return id
	}
	return id + "." + v.token
}
func (v roleMemoryView) localID(id string) (string, bool) {
	if v.token == "" {
		return id, true
	}
	return strings.CutSuffix(id, "."+v.token)
}

func (s *Server) memoryRoute(next http.HandlerFunc) http.HandlerFunc {
	return s.protected(func(w http.ResponseWriter, r *http.Request) {
		m := s.manager
		if m.bridge == nil || r.PathValue("kind") == "activity" {
			next(w, r)
			return
		}
		m.mu.Lock()
		view := roleMemoryView{store: m.memory, token: m.desktopRoundScopeLocked(), linked: m.config.linked()}
		dir := m.stateDirFor(m.config, m.executionEpoch)
		m.mu.Unlock()
		field := "scope"
		if strings.HasPrefix(r.Pattern, "GET /api/companion/memory/") || strings.HasPrefix(r.Pattern, "POST /api/companion/memory/") {
			field = "id"
		}
		if raw := r.PathValue(field); raw != "" {
			id, ok := view.localID(raw)
			if !ok {
				fail(w, 409, "记忆来源已切换，请刷新会话列表")
				return
			}
			r.SetPathValue(field, id)
		}
		if view.linked {
			// These routes rely on the independent agent's model, platform
			// imports or local tools. Never delegate them across sources.
			switch r.Pattern {
			case "POST /api/companion/memory/{id}/observe-share", "POST /api/companion/memory/{id}/reply-share", "POST /api/companion/memory/{id}/refresh-shares",
				"POST /api/companion/memory/{id}/compress", "GET /api/companion/memory/{id}/compression", "POST /api/memory/{scope}/rebuild",
				"POST /api/memory/{scope}/reconcile-native-source", "POST /api/memory/{scope}/source-conflicts", "POST /api/memory/{scope}/relationship-correction":
				fail(w, 409, "该操作依赖独立模式的服务，当前工作站记忆未改动")
				return
			}
			store, release, err := m.acquireStationMemory(dir)
			if err != nil {
				fail(w, 503, "工作站来源的会话记忆暂时不可用")
				return
			}
			defer release()
			view.store = store
		}
		next(w, r.WithContext(context.WithValue(r.Context(), roleMemoryKey{}, view)))
	})
}
