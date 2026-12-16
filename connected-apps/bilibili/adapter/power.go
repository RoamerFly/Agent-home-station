package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/workspacefs"
)

const powerName = "power.json"

type PowerState struct {
	Enabled  bool   `json:"enabled"`
	Revision uint64 `json:"revision"`
}

func (p *PublicApp) Power() (PowerState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.loadPower()
}

func (p *PublicApp) loadPower() (PowerState, error) {
	var state PowerState
	root, err := workspacefs.OpenPath(p.privateDirectory)
	if errors.Is(err, os.ErrNotExist) {
		return PowerState{Enabled: true}, nil
	}
	if err != nil {
		return state, err
	}
	defer root.Close()
	f, err := workspacefs.OpenRegular(root, powerName)
	if errors.Is(err, os.ErrNotExist) {
		return PowerState{Enabled: true}, nil
	}
	if err != nil {
		return state, err
	}
	defer f.Close()
	var saved struct {
		Enabled  *bool  `json:"enabled"`
		Revision uint64 `json:"revision"`
	}
	raw, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil || len(raw) > 1024 || json.Unmarshal(raw, &saved) != nil || saved.Enabled == nil || saved.Revision == 0 {
		return state, apphost.ErrUnavailable
	}
	return PowerState{Enabled: *saved.Enabled, Revision: saved.Revision}, nil
}

func (p *PublicApp) SetPower(expected uint64, enabled bool) (PowerState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	state, err := p.loadPower()
	if err != nil {
		return state, err
	}
	if expected != state.Revision || state.Revision == ^uint64(0) {
		return state, ErrConflict
	}
	if enabled == state.Enabled {
		return state, nil
	}
	next := PowerState{Enabled: enabled, Revision: state.Revision + 1}
	if err := p.savePrivateJSON(powerName, next); err != nil {
		return state, err
	}
	p.cancelReads()
	p.readGrant, p.cancelReads = context.WithCancel(context.Background())
	return next, nil
}

func (p *PublicApp) powered() bool {
	state, err := p.Power()
	return err == nil && state.Enabled
}
