package admin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"

	"wechat-bot/internal/workbenchlink"
)

func NewDesktopManager(dir, stateDir string, native Native) (*Manager, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	return newManager(dir, stateDir, native, nil, true, nil, windowsBridge{base})
}

type windowsBridge struct{ base string }

func (windowsBridge) protect(path string, data []byte, seal bool) ([]byte, error) {
	return workbenchlink.Protect(path, data, seal)
}
func scopeFor(dir string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(dir))) }
func (b windowsBridge) bind(dir, revision string) error {
	return workbenchlink.BindWeChat(b.base, scopeFor(dir), revision)
}

var errStationChanged = errors.New("工作站连接、模型或人格已变化。请在工作站允许微信连接，再重新保存模型来源")

func (b windowsBridge) read(ctx context.Context, dir string, inherit bool, revision string) (DesktopAI, error) {
	grant, err := workbenchlink.LoadFor(b.base, "wechat")
	if err != nil {
		return DesktopAI{}, errStationChanged
	}
	reply, err := grant.Call(ctx, workbenchlink.Request{Operation: "review-context", Revision: revision, Inherit: inherit, WeChat: &workbenchlink.WeChatInput{Scope: scopeFor(dir)}})
	if err != nil || !reply.ChatAvailable || reply.Meter.StationRevision == "" || inherit != (reply.Meter.PersonaVersion != "") {
		return DesktopAI{}, errStationChanged
	}
	return DesktopAI{Source: "station", Inherit: inherit, Revision: revision, Model: reply.Model, Grant: grant.ID, Station: reply.Meter.StationRevision, Persona: reply.Meter.PersonaVersion}, nil
}
func (b windowsBridge) snapshot(ctx context.Context, dir string, inherit bool) (DesktopAI, error) {
	return b.read(ctx, dir, inherit, "")
}
func (b windowsBridge) verify(ctx context.Context, dir string, a DesktopAI) error {
	if !workbenchlink.CurrentWeChat(b.base, scopeFor(dir), a.Revision) {
		return errStationChanged
	}
	snap, err := b.read(ctx, dir, a.Inherit, a.Revision)
	if err != nil || snap != a {
		return errStationChanged
	}
	return ctx.Err()
}
func (b windowsBridge) reply(ctx context.Context, dir string, a DesktopAI, role string, messages []map[string]string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if !workbenchlink.CurrentWeChat(b.base, scopeFor(dir), a.Revision) {
		return "", errStationChanged
	}
	grant, err := workbenchlink.LoadFor(b.base, "wechat")
	if err != nil || grant.ID != a.Grant {
		return "", errStationChanged
	}
	response, err := grant.Call(ctx, workbenchlink.Request{Operation: "wechat-text", Revision: a.Revision, Inherit: a.Inherit, Role: role, ExpectedStation: a.Station, ExpectedPersona: a.Persona, WeChat: &workbenchlink.WeChatInput{Scope: scopeFor(dir), Messages: messages}})
	if err != nil {
		return "", err
	}
	if err = b.verify(ctx, dir, a); err != nil {
		return "", err
	}
	return response.Text, nil
}
