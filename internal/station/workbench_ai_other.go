//go:build !windows

package station

import (
	"net/http"
	"wechat-bot/internal/websession"
)

func (*localChatService) workbenchAIRoutes(*websession.Store, *http.ServeMux) {}
