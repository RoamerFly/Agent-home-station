package linuxnative

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

func (s *Sender) BindRetryLimit(fn func(int64)) {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	s.onRetryLimit = fn
}

// BindProtection installs a per-account barrier before publishing this sender.
// ForAccount can share the underlying transport, so match the exact path boundary.
func (s *Sender) BindProtection(blocked func() bool, after int64, notify func(int64)) {
	s.pushMu.Lock()
	s.onAuthRequired = notify
	if after > s.pushCursor {
		s.pushCursor = after
	}
	s.pushMu.Unlock()
	base := s.accountPath()
	s.guardHTTPRequests(func(r *http.Request) (func(), error) {
		path := r.URL.EscapedPath()
		if !blocked() || (path != base && !strings.HasPrefix(path, base+"/")) {
			return nil, nil
		}
		if path == base && (r.Method == http.MethodGet || r.Method == http.MethodPatch) || path == base+"/auth/disconnect" && r.Method == http.MethodPost {
			return nil, nil
		}
		return nil, ErrWriteNotAdmitted
	})
}

// SetAutoConnect changes the saved preference only. Enabling it never
// creates a login or initiates a send.
func (s *Sender) SetAutoConnect(ctx context.Context, enabled bool) error {
	body := []byte(`{"autoConnect":false}`)
	if enabled {
		body = []byte(`{"autoConnect":true}`)
	}
	resp, err := s.do(ctx, http.MethodPatch, s.accountPath(), body, randomKey())
	if err != nil {
		return errors.New("无法连接本机微信服务")
	}
	defer resp.Body.Close()
	var result struct {
		ID          string
		AutoConnect *bool
	}
	if resp.StatusCode != 200 || !decodeBounded(resp.Body, &result) || result.ID != s.account || result.AutoConnect == nil || *result.AutoConnect != enabled {
		return errors.New("未能确认自动连接设置")
	}
	if enabled {
		s.pushMu.Lock()
		s.pushAuthRequired = false
		s.pushMu.Unlock()
	}
	return nil
}

// DisconnectRetainingTrust never logs out or forgets the saved device.
func (s *Sender) DisconnectRetainingTrust(ctx context.Context) error {
	resp, err := s.do(ctx, http.MethodPost, s.accountPath()+"/auth/disconnect", nil, randomKey())
	if err != nil {
		return errors.New("无法连接本机微信服务")
	}
	defer resp.Body.Close()
	var result struct {
		State         string
		TrustRetained bool
	}
	if resp.StatusCode != 200 || !decodeBounded(resp.Body, &result) || result.State != "disconnected" || !result.TrustRetained {
		return errors.New("未确认保留资料断开连接")
	}
	return nil
}
