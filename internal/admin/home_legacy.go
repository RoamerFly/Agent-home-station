//go:build !workbench_wechat

package admin

import (
	"net/http"
	"wechat-bot/internal/station"
)

func (s *Server) registerLegacyHome(mux *http.ServeMux) {
	m := s.manager
	station.RegisterLegacyHomeRoutes(s.auth, mux, m.fish, m.managedRoot(), m.dir)
}
