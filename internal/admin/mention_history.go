package admin

import (
	"context"
	"time"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/linuxnative"
)

// Manual independent retries and memory repairs must not import a station
// reply, even if the native service can still read it in the same thread.
func (m *Manager) desktopHistory(ctx context.Context) func(linuxnative.Message) bool {
	if m.bridge == nil {
		return func(linuxnative.Message) bool { return true }
	}
	m.mu.Lock()
	linked := m.config.linked()
	dir := m.stateDirFor(m.config, m.executionEpoch)
	scope := m.desktopRoundScopeLocked()
	m.mu.Unlock()
	if linked {
		return func(linuxnative.Message) bool { return false }
	}
	check := bot.CheckpointHistory(ctx, dir, m.memory)
	return func(msg linuxnative.Message) bool {
		return msg.AccountID == m.native.Account() && m.desktopRoundScope() == scope && check(msg)
	}
}

// The legacy console has no separate history-grant epoch. Recheck its current
// reply rule and memory permissions for every candidate. The bot checks
// source quarantine and recall generations against its memory store.
func (m *Manager) mentionHistoryAllowed(ctx context.Context, candidate linuxnative.Message) bool {
	if ctx.Err() != nil || candidate.AccountID != m.native.Account() ||
		!wechatapp.ValidGroup(candidate.ThreadID) || candidate.ID == "" {
		return false
	}
	if _, err := time.Parse(time.RFC3339Nano, candidate.CreatedAt); err != nil {
		return false
	}
	c := m.Config().Config
	if !c.Companion.Permissions.Remember {
		return false
	}
	for _, rule := range c.GroupRules {
		if rule.ID != candidate.ThreadID {
			continue
		}
		return rule.Mode == "mention"
	}
	return false
}
