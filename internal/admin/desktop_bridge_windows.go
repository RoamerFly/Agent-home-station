package admin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"

	"wechat-bot/internal/deepseek"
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
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	// A rejected or interrupted call cannot justify another model request
	// unless the original account binding and station snapshot still match.
	if verifyErr := b.verify(ctx, dir, a); verifyErr != nil {
		return "", verifyErr
	}
	if err != nil {
		if d := response.WeChatFailure; d != nil && d.Code != "" && response.Meter.StationRevision == a.Station && response.Meter.PersonaVersion == a.Persona && response.Model == a.Model {
			return "", &deepseek.RequestError{Diagnostics: deepseek.Diagnostics{
				Code: d.Code, Stage: "station_model", HTTPStatus: d.HTTPStatus, Retryable: d.Retryable, RetryDelayMS: d.RetryDelayMS, Attempts: d.Attempts, MaxAttempts: d.MaxAttempts,
			}}
		}
		if errors.Is(err, workbenchlink.ErrOffline) {
			return "", &deepseek.RequestError{Diagnostics: deepseek.Diagnostics{Code: "model_connection_closed", Stage: "station_model", Retryable: true}}
		}
		return "", err
	}
	return response.Text, nil
}
