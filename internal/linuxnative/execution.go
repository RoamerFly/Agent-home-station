package linuxnative

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
)

type executionGuardKey struct{}

// WithExecutionGuard ties incoming events to the login claimed by a worker.
func WithExecutionGuard(ctx context.Context, guard func(context.Context) error) context.Context {
	return context.WithValue(ctx, executionGuardKey{}, guard)
}
func verifyExecution(ctx context.Context) error {
	if guard, _ := ctx.Value(executionGuardKey{}).(func(context.Context) error); guard != nil {
		return guard(ctx)
	}
	return nil
}

// ExecutionScope is separate from a local account slot, a display name and
// a server identity. Only a validated online login can certify this value.
func (s *Sender) ExecutionScope(ctx context.Context) (string, error) {
	var status struct {
		AccountID      string `json:"id"`
		Authenticated  bool   `json:"authenticated"`
		Connection     string `json:"connection"`
		ExecutionScope string `json:"executionScope"`
	}
	err := s.readJSON(ctx, s.accountPath()+"?identityOnly=true", &status)
	id := status.ExecutionScope
	_, decodeErr := hex.DecodeString(id)
	if err != nil || !status.Authenticated || status.Connection != "online" || status.AccountID == "" || status.AccountID != s.account || len(id) != 64 || decodeErr != nil || strings.ToLower(id) != id {
		return "", errors.New("未能确认微信登录身份，请核对登录状态和原生服务版本")
	}
	return id, nil
}
