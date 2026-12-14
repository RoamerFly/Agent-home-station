package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/linuxnative"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

type wechatBinding struct {
	Digest string
	Epoch  string
}

func (m *Manager) readWechatBinding() (wechatBinding, error) {
	var b wechatBinding
	data, err := os.ReadFile(filepath.Join(m.dir, "execution-binding"))
	if errors.Is(err, os.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	if json.Unmarshal(data, &b) != nil || len(b.Digest) != 64 {
		return b, errAccountChanged
	}
	return b, nil
}

// Called with the per-login lock. Only an opaque owner fingerprint is shared.
// Returning from another owner starts at the live tail, never its backlog.
// A normal restart of this owner must resume its durable checkpoint.
func (m *Manager) bindWechatExecution(dir, digest string) error {
	b, err := m.readWechatBinding()
	if err != nil {
		return err
	}
	if b.Digest != "" && b.Digest != digest {
		return errAccountChanged
	}
	path := filepath.Join(dir, digest+".owner")
	last, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	owner := func() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(m.dir+"\x00"+b.Epoch))) }
	if (b.Digest != "" || err == nil) && (b.Digest == "" || string(last) != owner()) {
		m.mu.Lock()
		c := m.config
		m.mu.Unlock()
		old := m.stateDirFor(c, b.Epoch)
		b.Epoch = rand.Text()
		if err := bot.CarryTextReceiptChecks(old, m.stateDirFor(c, b.Epoch), m.native.Account()); err != nil {
			return err
		}
	}
	b.Digest = digest
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if err = hostfile.WritePrivate(filepath.Join(m.dir, "execution-binding"), data); err != nil {
		return err
	}
	m.mu.Lock()
	m.executionEpoch = b.Epoch
	m.mu.Unlock()
	return hostfile.WritePrivate(path, []byte(owner()))
}

type executionIdentity interface {
	ExecutionScope(context.Context) (string, error)
}

var (
	errAccountBusy    = errors.New("该微信账号已由另一工作台处理")
	errAccountChanged = errors.New("微信登录身份已变化，请重新核对账号")
)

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
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	id, err := e.client.ExecutionScope(check)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || id != e.scope {
		e.cancel(errAccountChanged)
		return errAccountChanged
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
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, nil, err
	}
	check, stop := context.WithTimeout(parent, 3*time.Second)
	scope, err := client.ExecutionScope(check)
	stop()
	if err != nil || scope == "" {
		return nil, nil, errAccountChanged
	}
	dir := filepath.Join(base, "AgentHome", "Connections", "WeChat")
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return nil, nil, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(scope)))
	unlock, err := hostfile.TryLock(filepath.Join(dir, digest+".lock"))
	root.Close()
	if err != nil {
		if hostfile.IsLockBusy(err) {
			return nil, nil, errAccountBusy
		}
		return nil, nil, err
	}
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
