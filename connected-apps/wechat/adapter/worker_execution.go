package adapter

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/workbench/wechatcoord"
)

// WorkerExecution coordinates one connection. The host supplies its private
// runtime directory after checking installation, relocation and permissions.
type WorkerExecution struct {
	loginMu   sync.RWMutex
	execution atomic.Pointer[stationLogin]
}

// Separate sender instances are also used by cross-chat forwarding, group
// actions and scheduled follow-ups. They may borrow only the active login.
type stationLogin struct {
	native *linuxnative.Sender
	admit  func(context.Context, *linuxnative.Sender) (func(), error)
}

// AdmitWrite shares the active consumer's login with an authorized side action.
func (w *WorkerExecution) AdmitWrite(ctx context.Context, native *linuxnative.Sender, runtimeDir string) (func(), error) {
	if runtimeDir == "" {
		return nil, wechatcoord.ErrChanged
	}
	// A side action racing startup must see the published lease, not
	// a spurious conflict with the same worker between Claim and Store.
	w.loginMu.RLock()
	if current := w.execution.Load(); current != nil {
		w.loginMu.RUnlock()
		if current.native == native {
			// The worker already holds its own per-run transport guard.
			return func() {}, nil
		}
		return current.admit(ctx, native)
	}
	release, err := claimOneWrite(ctx, native, runtimeDir)
	if err != nil {
		w.loginMu.RUnlock()
		return nil, err
	}
	return func() { release(); w.loginMu.RUnlock() }, nil
}

// AdmitUnconfiguredWrite applies the same account lock before a worker
// directory exists. There is no local binding to update or take over.
func AdmitUnconfiguredWrite(ctx context.Context, native *linuxnative.Sender) (func(), error) {
	return claimOneWrite(ctx, native, "")
}

func claimOneWrite(ctx context.Context, native *linuxnative.Sender, runtimeDir string) (func(), error) {
	// A one-off action must not take over the event cursor or leave an
	// ownership marker. Serialize it with automated consumers nonetheless.
	lease, err := wechatcoord.Claim(ctx, native)
	if err != nil {
		return nil, err
	}
	if runtimeDir != "" {
		b, readErr := wechatcoord.ReadBinding(runtimeDir)
		if readErr != nil || b.Digest != "" && b.Digest != lease.Digest {
			lease.Close()
			return nil, wechatcoord.ErrChanged
		}
	}
	if err = wechatcoord.Verify(ctx, native, lease.Scope); err != nil {
		lease.Close()
		return nil, err
	}
	return lease.Close, nil
}

// Keep explicit schedules local to the connection. Only the incoming cursor,
// conversation backlog and associated deliveries belong to a particular turn
// of ownership. An ordinary restart reopens the same queue.
func executionQueue(runtimeDir, epoch string) string {
	queue := filepath.Join(runtimeDir, "queue")
	if epoch == "" {
		return queue
	}
	return filepath.Join(queue, "login-"+epoch)
}

// Claim begins a worker run after native login. Keep release deferred until
// the queue and all its tools have stopped.
func (w *WorkerExecution) Claim(ctx context.Context, run *WorkerRun, native *linuxnative.Sender, runtimeDir string) (context.Context, string, func(), error) {
	guarded, queue, release, err := w.claimExecution(ctx, run, native, runtimeDir)
	if err != nil && run != nil && ctx.Err() == nil && (errors.Is(err, wechatcoord.ErrBusy) || errors.Is(err, wechatcoord.ErrChanged)) {
		run.BlockExecution(errors.Is(err, wechatcoord.ErrBusy))
	}
	return guarded, queue, release, err
}

func (w *WorkerExecution) claimExecution(parent context.Context, run *WorkerRun, native *linuxnative.Sender, runtimeDir string) (context.Context, string, func(), error) {
	if runtimeDir == "" {
		return nil, "", nil, wechatcoord.ErrChanged
	}
	w.loginMu.Lock()
	defer w.loginMu.Unlock()
	lease, err := wechatcoord.Claim(parent, native)
	if err != nil {
		return nil, "", nil, err
	}
	if err = wechatcoord.Verify(parent, native, lease.Scope); err != nil {
		lease.Close()
		return nil, "", nil, err
	}
	binding, err := wechatcoord.Bind(runtimeDir, lease.Dir, lease.Digest, func(old, next string) error {
		return bot.CarryReceiptChecks(executionQueue(runtimeDir, old), executionQueue(runtimeDir, next), native.Account())
	})
	if err != nil {
		lease.Close()
		return nil, "", nil, err
	}

	ctx, cancel := context.WithCancel(parent)
	verifySender := func(check context.Context, sender *linuxnative.Sender) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := wechatcoord.Verify(check, sender, lease.Scope); err != nil {
			if ctx.Err() == nil && errors.Is(err, wechatcoord.ErrChanged) {
				run.BlockExecution(false)
			}
			return err
		}
		return ctx.Err()
	}
	// Keep the account claimed through the last admitted response, including
	// requests whose caller detached cancellation for receipt handling.
	var writes sync.RWMutex
	admit := func(check context.Context, sender *linuxnative.Sender) (func(), error) {
		writes.RLock()
		if err := verifySender(check, sender); err != nil {
			writes.RUnlock()
			return nil, err
		}
		return writes.RUnlock, nil
	}
	verify := func(check context.Context) error { return verifySender(check, native) }
	native.GuardChanges(func(check context.Context) (func(), error) { return admit(check, native) })
	w.execution.Store(&stationLogin{native, admit})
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
				if verify(ctx) != nil {
					return
				}
			}
		}
	}()
	return linuxnative.WithExecutionGuard(ctx, verify), executionQueue(runtimeDir, binding.Epoch), func() {
		cancel()
		<-done
		writes.Lock()
		w.execution.Store(nil)
		lease.Close()
		writes.Unlock()
	}, nil
}
