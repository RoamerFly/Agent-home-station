package wechatdesktop

import (
	"context"
	"errors"

	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/sending"
)

// No platform calls, including reads, can fall back to a running station.
type offline struct{}

var errOffline = errors.New("此预览未附带微信原生服务，暂时无法登录或收发消息")

func (offline) OfflineReason() string                    { return errOffline.Error() }
func (offline) Account() string                          { return "desktop" }
func (offline) Ready() bool                              { return false }
func (offline) Identity(context.Context) (string, error) { return "", errOffline }
func (offline) Events(context.Context, string) (linuxnative.EventPage, error) {
	return linuxnative.EventPage{}, errOffline
}
func (offline) Message(context.Context, string) (linuxnative.Message, error) {
	return linuxnative.Message{}, errOffline
}
func (offline) SendText(context.Context, sending.TextRequest) (sending.Receipt, error) {
	return sending.Receipt{}, errOffline
}
func (offline) Status(context.Context) (linuxnative.Status, error) {
	return linuxnative.Status{Connection: "unavailable"}, errOffline
}
func (offline) Groups(context.Context, string) ([]linuxnative.Group, error) { return nil, errOffline }
func (offline) BeginLogin(context.Context, string) (linuxnative.LoginOperation, error) {
	return linuxnative.LoginOperation{}, errOffline
}
func (offline) LoginStatus(context.Context, string) (linuxnative.LoginOperation, error) {
	return linuxnative.LoginOperation{}, errOffline
}
func (offline) LoginQR(context.Context, string, int) ([]byte, error) { return nil, errOffline }
