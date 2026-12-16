package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

// runtimeConfig is private: unlike Config(), it must retain credentials during reload.
func (m *Manager) runtimeConfig() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneConfig(m.config)
}
func (m *Manager) loadJournal() error {
	data, err := os.ReadFile(filepath.Join(m.dir, "activity.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || len(data) > 32<<20 || json.Unmarshal(data, &m.journal) != nil || len(m.journal) > 20000 {
		return errors.New("消息活动日志不可读，未自动覆盖")
	}
	return m.pruneJournal(time.Now())
}
func logText(s string, limit int) string {
	if !utf8.ValidString(s) {
		return "[编码无效]"
	}
	if len(s) <= limit {
		return s
	}
	s = s[:limit]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…[截断]"
}
func hideProviderKey(key string, fields ...*string) {
	if key == "" {
		return
	}
	for _, field := range fields {
		*field = strings.ReplaceAll(*field, key, "[已隐藏密钥]")
	}
}

// Diagnostic pointers and slices can belong to another observer. Redact a
// private copy without changing its error classification or counters.
func safeReviewFailure(key string, failure *companion.ReviewFailure) *companion.ReviewFailure {
	if failure == nil || key == "" {
		return failure
	}
	copy := *failure
	hideProviderKey(key, &copy.Code, &copy.Stage, &copy.ReviewState, &copy.Detail)
	copy.ViolationKinds = append([]string(nil), failure.ViolationKinds...)
	for i := range copy.ViolationKinds {
		hideProviderKey(key, &copy.ViolationKinds[i])
	}
	if failure.Request != nil {
		d := *failure.Request
		hideProviderKey(key, &d.Code, &d.Stage, &d.FinishReason, &d.ProtocolCode)
		copy.Request = &d
	}
	return &copy
}

func (entry *LogEntry) hideProviderKey(key string) {
	hideProviderKey(key, &entry.Content, &entry.Source, &entry.SenderName, &entry.Reason, &entry.DecisionNote,
		&entry.Query, &entry.Tool, &entry.ToolArgs, &entry.TargetURL, &entry.Effect, &entry.ToolStage, &entry.ToolCode,
		&entry.ModelStage, &entry.ModelProtocolCode, &entry.ModelFinishReason, &entry.UsageModel, &entry.UsagePurpose, &entry.UsagePriceSource)
	entry.ReviewFailure = safeReviewFailure(key, entry.ReviewFailure)
}

func (m *Manager) record(r bot.Record) {
	// Redact before the surf journal and before any field is truncated.
	m.mu.Lock()
	key := m.config.APIKey
	m.mu.Unlock()
	hideProviderKey(key, &r.Content, &r.Reason, &r.DecisionNote, &r.Query, &r.Tool, &r.ToolArgs, &r.TargetURL, &r.Effect,
		&r.ToolStage, &r.ToolCode, &r.ModelStage, &r.ModelProtocolCode, &r.ModelFinishReason, &r.UsageModel, &r.UsagePurpose, &r.UsagePriceSource)
	r.ReviewFailure = safeReviewFailure(key, r.ReviewFailure)
	if m.surfHistory != nil {
		if err := m.surfHistory.recordActivity(r); err != nil {
			r.Reason = "surf_history_persistence_failed"
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	entry := LogEntry{DesktopRoundScope: m.desktopRoundScopeLocked(), MessageTime: r.MessageTime, SchemaVersion: 2, ID: m.nextLogIDLocked(), Time: now.Format(time.RFC3339Nano), Event: r.Event, Category: r.Category, ThreadID: logText(r.ThreadID, 256), Sender: logText(r.Sender, 256), Content: logText(r.Content, len(r.Content)), Reason: logText(r.Reason, 512), Status: r.Status, MessageID: logText(r.MessageID, 512), Origin: r.Origin}
	entry.SourceKind = "private"
	if strings.HasPrefix(r.MessageID, "surf-") {
		entry.Origin = "surf"
	}
	entry.SendID = logText(r.SendID, 128)
	entry.ReceiptRef = logText(r.ReceiptRef, 64)
	entry.RelatedMessageID = logText(r.RelatedMessageID, 512)
	entry.DecisionNote = logText(r.DecisionNote, 512)
	entry.CallID = logText(r.CallID, 128)
	entry.Tool = logText(r.Tool, 160)
	entry.ToolArgs = logText(r.ToolArgs, 512)
	entry.Effect = logText(r.Effect, 512)
	entry.ToolCacheHit = r.ToolCacheHit
	entry.ToolRequests = r.ToolRequests
	entry.ToolRetries = r.ToolRetries
	entry.ToolHTTPStatus = r.ToolHTTPStatus
	entry.ToolCode = logText(r.ToolCode, 64)
	entry.ToolStage = logText(r.ToolStage, 64)
	entry.TargetURL = logText(r.TargetURL, 2048)
	entry.Query = logText(r.Query, 512)
	entry.DurationMS = r.DurationMS
	entry.Bytes = r.Bytes
	entry.MediaCount = r.MediaCount
	entry.ModelHTTPStatus = r.ModelHTTPStatus
	entry.ModelAttempts = r.ModelAttempts
	entry.ModelMaxAttempts = r.ModelMaxAttempts
	entry.ModelStage = logText(r.ModelStage, 64)
	entry.ModelRetryDelayMS = r.ModelRetryDelayMS
	entry.ModelFinishReason = logText(r.ModelFinishReason, 64)
	entry.ModelContentBytes = r.ModelContentBytes
	entry.ModelJSONValid = r.ModelJSONValid
	entry.ModelFormatAttempt = r.ModelFormatAttempt
	entry.ModelMaxFormatAttempts = r.ModelMaxFormatAttempts
	entry.ModelProtocolCode = logText(r.ModelProtocolCode, 64)
	entry.ReviewFailure = r.ReviewFailure
	entry.UsageModel = logText(r.UsageModel, 128)
	entry.UsagePurpose = logText(r.UsagePurpose, 128)
	entry.UsagePriceSource = r.UsagePriceSource
	entry.UsageReported = r.UsageReported
	entry.UsagePriced = r.UsagePriced
	entry.CacheHitReported = r.CacheHitReported
	entry.InputTokens = r.InputTokens
	entry.OutputTokens = r.OutputTokens
	entry.CacheHitTokens = r.CacheHitTokens
	entry.EstimatedCosts = r.EstimatedCosts
	entry.RetryAttempts = r.RetryAttempts
	entry.RetryAt = r.RetryAt
	entry.Source = r.ThreadID
	if r.ThreadID == "" {
		entry.SourceKind = "system"
		entry.Source = "工具与系统"
	}
	if strings.HasSuffix(r.ThreadID, "@chatroom") {
		entry.SourceKind = "group"
		entry.Source = "群聊"
		for _, rule := range m.config.GroupRules {
			if rule.ID == r.ThreadID && rule.Name != "" {
				entry.Source = rule.Name
				break
			}
		}
	}
	if r.ThreadID == "filehelper" {
		entry.Source = "文件传输助手"
	}
	hideProviderKey(key, &entry.Source)
	if m.config.APIKey != key {
		entry.hideProviderKey(m.config.APIKey)
	}
	// Keep full bodies outside the bounded activity index, including after archive rotation.
	if err := m.storeLogContent(&entry); err != nil {
		m.storageError = "完整执行内容保存失败：" + err.Error()
		m.status.LastEvent = "message_log_persistence_failed"
		return
	}
	m.journal = append(m.journal, entry)
	if err := m.pruneJournal(now); err != nil {
		m.storageError = "日志归档失败，活跃记录暂不裁剪，请检查目录与磁盘空间"
	} else {
		m.storageError = ""
	}
	data, err := json.Marshal(m.journal)
	if err != nil || len(data) > 32<<20 || len(m.journal) > 20000 || writePrivate(filepath.Join(m.dir, "activity.json"), data) != nil {
		m.status.LastEvent = "message_log_persistence_failed"
		m.storageError = "日志未能保存，请检查目录权限、空间与活跃记录上限"
	}
}
func (m *Manager) Logs() []LogEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := append(append([]LogEntry{}, m.logs...), m.journal...)
	for i := range out {
		m.restoreLogContent(&out[i])
		out[i].hideProviderKey(m.config.APIKey)
		if out[i].Category == "" {
			out[i].Category = eventCategory(out[i].Event)
		}
		if out[i].ID == "" {
			out[i].ID = fmt.Sprintf("system:%s:%s:%d", out[i].Time, out[i].Event, i)
		}
		if out[i].SourceKind == "" {
			out[i].SourceKind = "system"
			out[i].Source = "系统"
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, out[i].Time)
		b, _ := time.Parse(time.RFC3339Nano, out[j].Time)
		return a.Before(b)
	})
	return out
}

func sendCategory(status string) string {
	if status == "failed" || status == "unknown" || status == "needs_review" {
		return "error"
	}
	return "sent"
}
func (m *Manager) manualContent(key string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.journal) - 1; i >= 0; i-- {
		if m.journal[i].MessageID == key && (m.journal[i].Content != "" || m.journal[i].ContentRef != "") {
			entry := m.journal[i]
			m.restoreLogContent(&entry)
			return entry.Content
		}
	}
	return ""
}
func (m *Manager) recordManualSend(input linuxnative.ToolSend, status string, reason string, sendID string) {
	content := input.Text
	if input.Kind != "text" {
		content = "[" + input.Kind + "] " + input.SourceID
		if source, ok := m.tools.source(input.SourceID, m.native.Account(), input.Kind); ok {
			content = "[" + input.Kind + "] " + source.Filename
		}
	}
	m.record(bot.Record{Event: "manual_send_submitted", Category: sendCategory(status), ThreadID: input.ThreadID, Content: content, Origin: "manual", Status: status, MessageID: input.IdempotencyKey, Reason: reason, SendID: sendID})
}

func eventCategory(event string) string {
	if strings.Contains(event, "failed") || strings.Contains(event, "error") || strings.Contains(event, "unknown") {
		return "error"
	}
	if strings.HasPrefix(event, "mcp_") || strings.HasPrefix(event, "plugin_") {
		return "tool"
	}
	if strings.HasPrefix(event, "character_") || strings.HasPrefix(event, "message_skipped") {
		return "decision"
	}
	return "system"
}

func (m *Manager) nextLogIDLocked() string {
	m.logSequence++
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), m.logSequence)
}
