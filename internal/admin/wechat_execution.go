package admin

import (
	"context"
	"errors"
	"time"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/workbench/wechatcoord"
)

type wechatBinding = wechatcoord.Binding
type executionIdentity = wechatcoord.Identity

var (
	errAccountBusy    = wechatcoord.ErrBusy
	errAccountChanged = wechatcoord.ErrChanged
)

func (m *Manager) readWechatBinding() (wechatBinding, error) {
	return wechatcoord.ReadBinding(m.dir)
}

func (m *Manager) bindWechatExecution(dir, digest string) error {
	b, err := wechatcoord.Bind(m.dir, dir, digest, func(old, next string) error {
		m.mu.Lock()
		c := m.config
		m.mu.Unlock()
		return bot.CarryReceiptChecks(m.stateDirFor(c, old), m.stateDirFor(c, next), m.native.Account())
	})
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.executionEpoch = b.Epoch
	m.mu.Unlock()
	return nil
}

type wechatExecution struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	client executionIdentity
	scope  string
}

func (e *wechatExecution) verify(ctx context.Context) error {
	if e.ctx.Err() != nil {
		return context.Cause(e.ctx)
	}
	if err := wechatcoord.Verify(ctx, e.client, e.scope); err != nil {
		if errors.Is(err, errAccountChanged) {
			e.cancel(err)
		}
		return err
	}
	return e.ctx.Err()
}

// The legacy Windows console and the standalone console use different private
// directories. The lock must be shared by login identity, never by directory.
// Hold it until worker, reminder and generation cleanup has finished.
func (m *Manager) claimWechatExecution(parent context.Context) (context.Context, func(), error) {
	client, ok := m.native.(executionIdentity)
	if !m.mobileRetired || !ok {
		return parent, func() {}, nil
	}
	owner, err := wechatcoord.Claim(parent, client)
	if err != nil {
		return nil, nil, err
	}
	scope, dir, digest, unlock := owner.Scope, owner.Dir, owner.Digest, owner.Close
	ctx, cancel := context.WithCancelCause(parent)
	lease := &wechatExecution{ctx: ctx, cancel: cancel, client: client, scope: scope}
	if err = lease.verify(ctx); err != nil {
		cancel(err)
		unlock()
		return nil, nil, err
	}
	err = m.bindWechatExecution(dir, digest)
	if err != nil {
		cancel(err)
		unlock()
		return nil, nil, err
	}
	m.mu.Lock()
	m.execution = lease
	m.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if lease.verify(ctx) != nil {
					return
				}
			}
		}
	}()
	return linuxnative.WithExecutionGuard(ctx, lease.verify), func() {
		cancel(context.Canceled)
		<-done
		m.mu.Lock()
		m.execution = nil
		lost := errors.Is(context.Cause(ctx), errAccountChanged)
		if lost {
			m.status.State = "identity_unverified"
		}
		m.mu.Unlock()
		unlock()
		if lost {
			m.log("wechat_identity_unverified")
		}
	}, nil
}
