//go:build !windows

package station

import (
	"context"
	"encoding/json"
	"net/http"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/websession"
)

type projectReview struct{}

type nativeTurn struct{}

func (t *localToolSet) bindNativeProject(func() bool) {}

func (t *localToolSet) validateNativeProject(context.Context) error { return nil }

func (t *localToolSet) nativeProjectTools(context.Context) []mcptools.Tool { return nil }

func (t *localToolSet) callNativeProject(context.Context, json.RawMessage) (string, error) {
	return "", errDirectoryDenied
}

func (s *localProjectTools) reviewProject(context.Context, *localProjectToolView, discoveredToolPackage) {
}

func (s *localProjectTools) projectApprovalRoutes(*websession.Store, *http.ServeMux) {}
