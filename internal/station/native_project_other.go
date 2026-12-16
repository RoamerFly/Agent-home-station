//go:build !windows

package station

import (
	"context"
	"encoding/json"
	"net/http"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/websession"
)

func (h *localChatService) projectTaskRoutes(*websession.Store, *http.ServeMux) {}

type projectReview struct{}
type workshopReview struct{}

func (*localToolSet) callWorkspaceMedia(context.Context, json.RawMessage) (string, error) {
	return "", errDirectoryDenied
}
func (*localToolSet) callWorkspaceNativeAudio(context.Context, string, json.RawMessage) (string, error) {
	return "", errDirectoryDenied
}

type readerTurn struct{}

func (*localToolSet) bindReaders(func() bool)               {}
func (*stationAttachmentTools) bindReaders(context.Context) {}
func (*readerTurn) tools(context.Context) []mcptools.Tool   { return nil }
func (*readerTurn) validate(context.Context) error          { return nil }
func (*readerTurn) call(context.Context, string, json.RawMessage) (string, error) {
	return "", errDirectoryDenied
}

func (*localToolSet) callWorkspaceProduct(context.Context, string, json.RawMessage) (string, error) {
	return "", errDirectoryDenied
}
func (*localToolSet) callWorkspaceDocument(context.Context, json.RawMessage) (string, error) {
	return "", errDirectoryDenied
}

func (*stationAttachmentTools) wechatFileStamp(context.Context) string          { return "" }
func (*stationAttachmentTools) listWechatFiles(context.Context) []mcptools.Tool { return nil }
func (*stationAttachmentTools) callWechatFile(context.Context, string, json.RawMessage) (string, error) {
	return "", errWechatProject
}

type nativeTurn struct{}

func (t *localToolSet) nativeWritable() bool { return false }
func (t *localToolSet) nativeCheckpoint(op companion.LocalToolCheckpoint) map[string]any {
	return map[string]any{"state": "grant_changed"}
}
func (t *localToolSet) callNativeChange(context.Context, string, json.RawMessage) (string, error) {
	return "", errDirectoryDenied
}

func (t *localToolSet) bindNativeProject(func() bool) {}

func (t *localToolSet) validateNativeProject(context.Context) error { return nil }

func (t *localToolSet) nativeProjectTools(context.Context) []mcptools.Tool { return nil }

func (t *localToolSet) callNativeProject(context.Context, json.RawMessage) (string, error) {
	return "", errDirectoryDenied
}

func (s *localProjectTools) reviewProject(context.Context, *localProjectToolView, discoveredToolPackage) {
}

func (s *localProjectTools) projectApprovalRoutes(*websession.Store, *http.ServeMux) {}
