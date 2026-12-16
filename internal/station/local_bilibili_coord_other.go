//go:build !windows

package station

import (
	"net/http"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/websession"
)

func coordinatePublication(p *apphost.Publisher) *apphost.Publisher { return p }

func (*biliWorkbench) interactionRoutes(*websession.Store, *http.ServeMux, *localHomeService) {}
