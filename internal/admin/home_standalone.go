//go:build workbench_wechat

package admin

import "net/http"

// A standalone package has no compatibility home.
func (*Server) registerLegacyHome(*http.ServeMux) {}
