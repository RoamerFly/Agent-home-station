// Package creatorcoord serializes account automation across independent
// workbenches and the compatibility host. No queue or login moves with a lock.
package creatorcoord

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

var ErrBusy = errors.New("另一工作台正在处理该账号的自动互动。原任务和回执保留，请先在原窗口停止自动互动或等待当前回合结束")
var ErrUnavailable = errors.New("无法核对本机自动互动的执行权限，请检查用户数据目录")

// Bilibili uses MID. Douyin uses the verified notice identity on both
// sides, not a profile ID. Per-target write locks remain independent.
func Claim(base, app, account string) (func(), error) {
	if account == "" || !filepath.IsAbs(base) || (app != "bilibili" && app != "douyin") {
		return nil, ErrUnavailable
	}
	dir := filepath.Join(base, "AgentHome", "Connections", "CreatorAutomation")
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer root.Close()
	name := fmt.Sprintf("%s-%x.lock", app, sha256.Sum256([]byte(account)))
	release, err := hostfile.TryLock(filepath.Join(dir, name))
	if hostfile.IsLockBusy(err) {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	return release, nil
}

func Local(app, account string) (func(), error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, ErrUnavailable
	}
	return Claim(base, app, account)
}
