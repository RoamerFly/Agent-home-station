package station

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"wechat-bot/internal/billing"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/websession"
)

type localCompressionUsage struct {
	Requests         int                `json:"requests"`
	ReportedRequests int                `json:"reported_requests"`
	InputTokens      int64              `json:"input_tokens"`
	OutputTokens     int64              `json:"output_tokens"`
	CacheHitTokens   int64              `json:"cache_hit_tokens"`
	EstimatedCosts   map[string]float64 `json:"estimated_costs"`
	CostIsEstimate   bool               `json:"cost_is_estimate"`
	CostKnown        bool               `json:"cost_known"`
}

// clearHistory affects only the owner's local chat scope. Store.Clear hides
// its source events from history and model recall, clears the active summary,
// and retires memories derived from that scope. It retains the private SQLite
// journal, application conversations, works, and model configuration.
func (h *localChatService) clearHistory(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.stopping.Load() {
		websession.Fail(w, http.StatusServiceUnavailable, "本机服务正在停止")
		return
	}
	// Do not cancel an in-flight chat or follow-up merely to clear the screen.
	// They share turn with this mutation, so neither can write after Clear.
	if !h.turn.TryLock() {
		websession.Fail(w, http.StatusConflict, "当前回合正在处理，请结束后再清空聊天")
		return
	}
	defer h.turn.Unlock()
	store, in, err := h.conversation()
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	count, err := store.LocalConversationCount(r.Context(), in)
	if err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "本机聊天记录暂不可读")
		return
	}
	scopeID := companion.ScopeID(in.Channel, in.Account, in.Thread)
	if _, err := store.Read(scopeID, localConversationConfig(""), time.Now()); err == nil {
		if err := store.Clear(scopeID); err != nil {
			websession.Fail(w, http.StatusServiceUnavailable, "聊天记录未清空，请稍后重试")
			return
		}
	} else if !errors.Is(err, companion.ErrMemoryScopeNotFound) || count != 0 {
		websession.Fail(w, http.StatusServiceUnavailable, "本机聊天状态暂不可读")
		return
	}
	// The source barrier above invalidates pending follow-ups. Reconcile them
	// now so the UI does not continue to show a background reply as pending.
	reconcileCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	_, followupErr := store.HasPendingLocalTaskFollowups(reconcileCtx, in)
	out := map[string]any{"status": "cleared", "cleared_messages": count}
	if followupErr != nil {
		out["warning"] = "聊天已清空，后台任务状态可在刷新后核对"
	}
	websession.Respond(w, http.StatusOK, out)
}

// compressHistory performs one bounded incremental batch using the normal
// source-bound summary. The uncompressed recent tail remains available to the
// model, while the original journal stays browseable in chat history.
func (h *localChatService) compressHistory(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.stopping.Load() {
		websession.Fail(w, http.StatusServiceUnavailable, "本机服务正在停止")
		return
	}
	if !h.turn.TryLock() {
		websession.Fail(w, http.StatusConflict, "当前回合正在处理，请结束后再压缩聊天")
		return
	}
	defer h.turn.Unlock()
	store, in, err := h.conversation()
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	settings, err := h.models.View()
	if err != nil {
		websession.Fail(w, http.StatusConflict, "本机模型配置不可读")
		return
	}
	config := localConversationConfig(settings.Persona)
	scopeID := companion.ScopeID(in.Channel, in.Account, in.Thread)
	before, err := store.Read(scopeID, config, time.Now())
	if errors.Is(err, companion.ErrMemoryScopeNotFound) {
		before = companion.Scope{}
	} else if err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "本机聊天状态暂不可读")
		return
	}
	usage := localCompressionUsage{EstimatedCosts: map[string]float64{}, CostIsEstimate: true, CostKnown: true}
	respond := func(after companion.Scope, changed bool, warning string) {
		status := "unchanged"
		if changed {
			status = "compressed"
		}
		out := map[string]any{
			"status": status, "changed": changed, "messages_total": len(after.Messages),
			"compressed_total": after.CompressedCount, "compressed_now": max(0, after.CompressedCount-before.CompressedCount),
			"recent_remaining":   max(0, len(after.Messages)-after.CompressedCount),
			"remaining_eligible": max(0, len(after.Messages)-after.CompressedCount-config.ContextConfig().RecentMessages),
			"model":              settings.Model, "usage": usage,
		}
		if warning != "" {
			out["warning"] = warning
		}
		websession.Respond(w, http.StatusOK, out)
	}
	if len(before.Messages)-before.CompressedCount <= config.ContextConfig().RecentMessages {
		respond(before, false, "")
		return
	}
	var model companion.LanguageModel
	if h.modelFactory != nil {
		model, err = h.modelFactory()
	} else {
		model, settings, err = h.models.ClientSnapshot()
	}
	if err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "本机模型暂不可用，聊天记录未改动")
		return
	}
	if client, ok := model.(interface{ CloseIdleConnections() }); ok {
		defer client.CloseIdleConnections()
	}
	engine, err := companion.New(localConversationConfig(settings.Persona), store, model, "本机聊天摘要")
	if err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "聊天压缩引擎暂不可用")
		return
	}
	h.busy.Store(true)
	defer h.busy.Store(false)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	var observed []deepseek.Usage
	ctx = deepseek.WithUsageObserver(deepseek.WithPurpose(ctx, "local_compression"), func(item deepseek.Usage) {
		observed = append(observed, item)
	})
	changed, compressErr := engine.CompressContext(ctx, in, true)
	// Record every provider response, including responses from an unsuccessful
	// compression. No callback means that the price and token count are unknown.
	var ledger *billing.Store
	var ledgerErr error
	if len(observed) > 0 {
		ledgerErr = os.MkdirAll(stationBillingDir(h.home.dataDir), 0700)
		if ledgerErr == nil {
			ledger, ledgerErr = billing.Open(stationBillingDir(h.home.dataDir))
		}
	}
	for _, item := range observed {
		usage.Requests++
		if item.Reported {
			usage.ReportedRequests++
			usage.InputTokens += item.Input
			usage.OutputTokens += item.Output
			usage.CacheHitTokens += item.CacheHit
		}
		if ledger == nil {
			usage.CostKnown = false
			continue
		}
		modelConfig := billing.ModelConfig{Provider: settings.Provider, BaseURL: settings.BaseURL, Model: settings.Model}
		if costs, known, _ := ledger.Estimate(modelConfig, item); known {
			for currency, amount := range costs {
				usage.EstimatedCosts[currency] += amount
			}
		} else {
			usage.CostKnown = false
		}
		if err := ledger.Record(modelConfig, item); err != nil {
			ledgerErr = err
		}
	}
	if changed && len(observed) == 0 {
		usage.CostKnown = false
	}
	if !usage.CostKnown {
		usage.EstimatedCosts = nil
	}
	if compressErr != nil {
		websession.Fail(w, http.StatusBadGateway, "聊天压缩未完成，原始记录已保留")
		return
	}
	after, err := store.Read(scopeID, config, time.Now())
	if err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "摘要状态暂不可读，请刷新后核对")
		return
	}
	warning := ""
	if ledgerErr != nil {
		warning = "摘要已保存，但模型用量账本暂不可写"
	}
	respond(after, changed, warning)
}
