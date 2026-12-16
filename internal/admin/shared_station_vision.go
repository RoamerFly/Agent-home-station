package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"wechat-bot/internal/deepseek"
)

const stationVisionPath = "/api/local/project-tools/media-understanding/vision"

func (m *Manager) sharedStationVision() (*permittedTools, bool) {
	p := &permittedTools{manager: m}
	info, err := os.Stat(p.stationToolPasswordPath())
	return p, err == nil && info.Mode().IsRegular()
}

func (m *Manager) sharedVisionReady(ctx context.Context) (bool, bool) {
	p, shared := m.sharedStationVision()
	if !shared {
		return false, false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	session, err := p.stationToolLogin(ctx)
	if err != nil {
		return true, false
	}
	_, err = p.stationVisionBinding(ctx, session)
	return true, err == nil
}

func (p *permittedTools) stationVisionBinding(ctx context.Context, session stationToolSession) (string, error) {
	if session.BaseURL != p.stationToolBaseURL() {
		return "", errors.New("media_station_vision_changed")
	}
	data, err := p.stationToolRequest(ctx, session, http.MethodGet, stationVisionPath+"?view=application", nil)
	var view struct {
		Ready   bool   `json:"ready"`
		Binding string `json:"binding"`
	}
	if err != nil || json.Unmarshal(data, &view) != nil || !view.Ready || view.Binding == "" {
		return "", errors.New("media_station_vision_unavailable")
	}
	return view.Binding, nil
}

// Bind the exact pixels and service at policy creation. Neither the session
// nor a changed model can authorize a different source on later publication.
func (p *permittedTools) bindSharedVision(ctx context.Context, source, prompt string, images []deepseek.Image, tokens int, origin func(context.Context) error) (*mediaPluginPolicy, error) {
	if origin == nil || source == "" || len(images) == 0 {
		return nil, errors.New("media_visual_origin_required")
	}
	if err := origin(ctx); err != nil {
		return nil, err
	}
	pixels := append([]deepseek.Image(nil), images...)
	for i := range pixels {
		pixels[i].Data = bytes.Clone(pixels[i].Data)
	}
	session, err := p.stationToolLogin(ctx)
	if err != nil {
		return nil, errors.New("media_station_vision_unavailable")
	}
	binding, err := p.stationVisionBinding(ctx, session)
	if err != nil {
		return nil, err
	}
	check := func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, shared := p.manager.sharedStationVision(); !shared || session.BaseURL != p.stationToolBaseURL() {
			return errors.New("media_station_vision_changed")
		}
		return origin(ctx)
	}
	if err = check(ctx); err != nil {
		return nil, err
	}
	completed := func(ctx context.Context) error {
		if err := check(ctx); err != nil {
			return err
		}
		if current, err := p.stationVisionBinding(ctx, session); err != nil || current != binding {
			return errors.New("media_station_vision_changed")
		}
		return check(ctx)
	}
	observe := func(ctx context.Context) (string, error) {
		if err := check(ctx); err != nil {
			return "", err
		}
		data, err := p.stationToolRequest(ctx, session, http.MethodPost, stationVisionPath+"/observe", map[string]any{"binding": binding, "source": "wechat:" + source, "prompt": prompt, "images": pixels, "tokens": tokens})
		if err != nil {
			return "", errors.New("media_station_vision_unavailable")
		}
		if err = check(ctx); err != nil {
			return "", err
		}
		var view struct {
			Text    string `json:"text"`
			Binding string `json:"binding"`
		}
		if json.Unmarshal(data, &view) != nil || view.Binding != binding || strings.TrimSpace(view.Text) == "" {
			return "", errors.New("media_station_vision_invalid")
		}
		if err := completed(ctx); err != nil {
			return "", err
		}
		return view.Text, nil
	}
	return &mediaPluginPolicy{shared: observe, sharedCheck: completed}, nil
}
