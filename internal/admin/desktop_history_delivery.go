package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/linuxnative"
)

// Keep routing mandatory even if permission disappears during generation.
// The group's default reply path must never take over.
func (a *stationConversationAccess) PrivateReplyRequired() bool { return a.read && a.trace.IsGroup }
func (a *stationConversationAccess) PrivateReplyTarget() string {
	if pin, _ := a.authorization(); a.PrivateReplyRequired() && pin != "" && pin == a.pin {
		return a.trace.Sender
	}
	return ""
}

type stationReceipt struct {
	Digest    string `json:"digest"`
	Attempted int    `json:"attempted"`
	Accepted  int    `json:"accepted"`
}

var errPrivateReceipt = errors.New("微信私聊投递结果待核对，请检查原会话，避免重复发送")

func (a *stationConversationAccess) checkPrivateRoute(ctx context.Context, target string) error {
	if target == "" || a.PrivateReplyTarget() != target || a.checkHistory(ctx) != nil {
		return errHistoryGrant
	}
	if _, ok := a.store.SourceForInput(a.trace); !ok {
		return errHistoryGrant
	}
	return nil
}

// The account lease serializes workers. Within one worker a retry can only
// look up the original native key. Persist no body in the operation ledger.
func (a *stationConversationAccess) RoutePrivateReply(ctx context.Context, messages []string) error {
	m := a.m
	native, ok := m.native.(nativeTools)
	if !ok || len(messages) == 0 {
		return errHistoryGrant
	}
	m.stationReplyMu.Lock()
	defer m.stationReplyMu.Unlock()
	target := a.PrivateReplyTarget()
	if err := a.checkPrivateRoute(ctx, target); err != nil {
		return err
	}
	dir := filepath.Join(m.currentWorkerStateDir(), "owner-replies")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return errPrivateReceipt
	}
	key := func(i int) string {
		return "cross-owner-reply-" + agentID(a.trace.Account, a.trace.Thread, a.trace.TraceID, target, fmt.Sprint(i))[:40]
	}
	path := filepath.Join(dir, key(0)+".json")
	payload, _ := json.Marshal(messages)
	digest := agentID(a.scope, a.pin, string(payload))
	receipt := stationReceipt{Digest: digest}
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &receipt) != nil || receipt.Digest != digest || receipt.Accepted < 0 || receipt.Attempted < receipt.Accepted || receipt.Attempted > len(messages) {
			return errPrivateReceipt
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errPrivateReceipt
	}
	save := func() error {
		body, _ := json.Marshal(receipt)
		return writePrivate(path, body)
	}
	for i, raw := range messages {
		if i < receipt.Accepted {
			continue
		}
		text := strings.TrimSpace(raw)
		if text == "" {
			return errPrivateReceipt
		}
		status, err := native.LookupSend(ctx, key(i))
		if errors.Is(err, linuxnative.ErrToolNotFound) && i == receipt.Attempted {
			receipt.Attempted = i + 1
			if save() != nil {
				return errPrivateReceipt
			}
			if err = a.checkPrivateRoute(ctx, target); err != nil {
				return err
			}
			status, err = m.submitWechat(ctx, native, linuxnative.ToolSend{ThreadID: target, Kind: "text", Text: text, IdempotencyKey: key(i)})
		} else if i >= receipt.Attempted {
			// A different source may already own this native key.
			return errPrivateReceipt
		}
		if err != nil || status.ID == "" || status.ThreadID != target || status.Kind != "" && status.Kind != "text" {
			return errPrivateReceipt
		}
		event := "cross_conversation_reply_queued"
		switch status.State {
		case "accepted":
			if status.ServerID == "" {
				return errPrivateReceipt
			}
			if receipt.Accepted == i {
				receipt.Accepted++
				if save() != nil {
					return errPrivateReceipt
				}
			}
			event = "agent_cross_send"
		case "queued", "running", "submitting", "pending":
		case "failed", "cancelled", "rejected", "needs_review":
			return errors.New("微信主人私聊投递失败，请核对发送记录")
		default:
			return errPrivateReceipt
		}
		m.record(bot.Record{Event: event, Category: "decision", ThreadID: target, Sender: a.trace.Sender, MessageID: a.trace.TraceID, Status: status.State, SendID: status.ID, Reason: "owner_private_default", Origin: "agent"})
	}
	return nil
}
