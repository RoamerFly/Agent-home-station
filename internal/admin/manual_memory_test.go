package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/linuxnative"
)

func TestManualReceiptMemory(t *testing.T) {
	f, _, _ := memberReminder(t)
	m := f.manager
	cfg := m.Config().Companion
	input := linuxnative.ToolSend{ThreadID: "room@chatroom", Kind: "text", Text: "synthetic quote", IdempotencyKey: "synthetic-manual"}
	raw, _ := json.Marshal(input)
	h := sha256.Sum256(raw)
	r := toolRecord{Account: m.native.Account(), Thread: input.ThreadID, Kind: "text", Key: input.IdempotencyKey, Created: time.Now().Add(-time.Minute), Hash: hex.EncodeToString(h[:])}
	s := linuxnative.ToolStatus{ThreadID: r.Thread, ID: "test", ServerID: "123", State: "accepted"}
	m.recordManualSend(input, "queued", "", "test")
	check := func(n int) {
		scope, err := m.memory.Read(companion.ScopeID("wechat", r.Account, r.Thread), cfg, time.Now())
		if err != nil || len(scope.Messages) != n {
			t.Fatalf("turns %d err %v", len(scope.Messages), err)
		}
		if n == 2 && (scope.Messages[0].DeliveryID != r.Key || scope.Messages[0].Text != input.Text || scope.Messages[1].Role != "user") {
			t.Fatal("receipt order")
		}
	}
	bad := s
	bad.State = "unknown"
	m.rememberManualText(r, bad)
	bad = s
	bad.ThreadID = "other"
	m.rememberManualText(r, bad)
	wrong := r
	wrong.Hash = "invalid"
	m.rememberManualText(wrong, s)
	check(1)
	m.rememberManualText(r, s)
	m.rememberManualText(r, s)
	check(2)
}
