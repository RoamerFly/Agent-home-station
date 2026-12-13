//go:build !windows

package station

import (
	"net/http"

	"wechat-bot/internal/websession"
)

func (*biliWorkbench) interactionRoutes(*websession.Store, *http.ServeMux, *localHomeService) {}
