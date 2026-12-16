// Package wechatcoord coordinates one automated consumer per native login
// across installations of the Windows workstation and WeChat workbench.
package wechatcoord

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

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

type Binding struct {
	Digest string
	Epoch  string
}

func ReadBinding(privateDir string) (Binding, error) {
	var b Binding
	data, err := os.ReadFile(filepath.Join(privateDir, "execution-binding"))
	if errors.Is(err, os.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	if json.Unmarshal(data, &b) != nil || len(b.Digest) != 64 || !ValidEpoch(b.Epoch) {
		return b, ErrChanged
	}
	return b, nil
}

// Called with the per-login lock. Only an opaque owner fingerprint is shared.
// Returning from another owner starts at the live tail, never its backlog.
// A normal restart of this owner must resume its durable checkpoint.
func Bind(privateDir, dir, digest string, carry func(old, next string) error) (Binding, error) {
	b, err := ReadBinding(privateDir)
	if err != nil {
		return b, err
	}
	if b.Digest != "" && b.Digest != digest {
		return b, ErrChanged
	}
	path := filepath.Join(dir, digest+".owner")
	last, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return b, err
	}
	owner := func() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(privateDir+"\x00"+b.Epoch))) }
	if (b.Digest != "" || err == nil) && (b.Digest == "" || string(last) != owner()) {
		old := b.Epoch
		b.Epoch = rand.Text()
		if err := carry(old, b.Epoch); err != nil {
			return b, err
		}
	}
	b.Digest = digest
	data, err := json.Marshal(b)
	if err != nil {
		return b, err
	}
	if err = hostfile.WritePrivate(filepath.Join(privateDir, "execution-binding"), data); err != nil {
		return b, err
	}
	return b, hostfile.WritePrivate(path, []byte(owner()))
}

// ValidEpoch recognizes the original queue or a crypto/rand.Text handoff ID.
func ValidEpoch(s string) bool {
	if s == "" {
		return true
	}
	if len(s) != 26 {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

type Identity interface {
	ExecutionScope(context.Context) (string, error)
}

var (
	ErrBusy    = errors.New("该微信账号已由另一工作台处理")
	ErrChanged = errors.New("微信登录身份已变化，请重新核对账号")
)

type Lease struct {
	Scope, Dir, Digest string
	Close              func()
}

func Claim(parent context.Context, client Identity) (*Lease, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	check, stop := context.WithTimeout(parent, 3*time.Second)
	scope, err := client.ExecutionScope(check)
	stop()
	if err != nil || scope == "" {
		return nil, ErrChanged
	}
	dir := filepath.Join(base, "AgentHome", "Connections", "WeChat")
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return nil, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(scope)))
	unlock, err := hostfile.TryLock(filepath.Join(dir, digest+".lock"))
	root.Close()
	if err != nil {
		if hostfile.IsLockBusy(err) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return &Lease{scope, dir, digest, unlock}, nil
}

func Verify(ctx context.Context, client Identity, scope string) error {
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	current, err := client.ExecutionScope(check)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || current == "" || current != scope {
		return ErrChanged
	}
	return nil
}

// Monitor keeps the login guarded until the owner cancels and joins the check.
func Monitor(ctx context.Context, verify func(context.Context) error) <-chan struct{} {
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
	return done
}
