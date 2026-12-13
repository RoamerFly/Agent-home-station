package admin

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
	"wechat-bot/internal/billing"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/deepseek"
)

type balanceCache struct {
	mu   sync.Mutex
	id   string
	at   time.Time
	view balanceView
}

func modelForBilling(c Config) billing.ModelConfig {
	return billing.ModelConfig{Provider: c.Provider, BaseURL: c.BaseURL, Model: c.Model, APIKey: c.APIKey}
}

// recordModelUsage attributes an existing provider response to its originating
// round. The aggregate billing ledger remains the source for account totals;
// this activity only stores counts and the same configured price estimate.
func (m *Manager) recordModelUsage(thread, message string, model billing.ModelConfig, u deepseek.Usage) {
	m.recordModelUsageDetail(thread, message, "", "", model, u)
}

func (m *Manager) recordModelUsageDetail(thread, message, tool, callID string, model billing.ModelConfig, u deepseek.Usage) {
	if thread == "" || message == "" {
		return
	}
	costs, priced, source := m.billing.Estimate(model, u)
	hideProviderKey(model.APIKey, &u.Model, &u.Purpose, &tool, &callID)
	m.record(bot.Record{Event: "model_usage", Category: "system", ThreadID: thread, MessageID: message,
		Origin: "model", Status: "recorded", Tool: tool, CallID: callID, UsageModel: u.Model, UsagePurpose: u.Purpose,
		UsageReported: u.Reported, UsagePriced: priced, CacheHitReported: u.CacheHitKnown(), UsagePriceSource: source,
		InputTokens: u.Input, OutputTokens: u.Output, CacheHitTokens: u.CacheHit, EstimatedCosts: costs})
}

type balanceView struct {
	State   string            `json:"state"`
	Checked time.Time         `json:"checked_at,omitempty"`
	Reason  string            `json:"reason,omitempty"`
	Data    *deepseek.Balance `json:"data,omitempty"`
}

func (s *Server) billingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/billing", s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		model := modelForBilling(s.manager.runtimeConfig())
		summary, err := s.manager.billing.CurrentSnapshot(model)
		if err != nil {
			fail(w, 503, "用量账本暂不可读，原记录保留")
			return
		}
		if !s.checkModelQuery(w, r, model) {
			return
		}
		respond(w, 200, summary)
	}))
	mux.HandleFunc("POST /api/billing/prices", s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in struct {
			ActiveID string `json:"active_id"`
			Reset    bool   `json:"reset"`
			billing.Prices
		}
		if !decode(w, r, &in) {
			return
		}
		m := s.manager
		m.op.Lock()
		defer m.op.Unlock()
		m.mu.Lock()
		c := cloneConfig(m.config)
		m.mu.Unlock()
		model := modelForBilling(c)
		if !s.checkModelQuery(w, r, model) {
			return
		}
		if in.ActiveID != billing.ModelID(model) {
			fail(w, 409, "服务商或模型已切换，请刷新单价再保存")
			return
		}
		price := &in.Prices
		if in.Reset {
			price = nil
		}
		err := m.billing.SetPrices(model, price)
		switch {
		case errors.Is(err, billing.ErrInvalidPrices), errors.Is(err, billing.ErrPriceLimit):
			fail(w, 400, err.Error())
		case err != nil:
			fail(w, 500, "单价保存失败")
		default:
			summary := m.billing.Snapshot(model)
			if s.checkModelQuery(w, r, model) {
				respond(w, 200, summary)
			}
		}
	}))
	mux.HandleFunc("POST /api/billing/balance", s.modelBalance((*deepseek.Client).Balance))
}

// These owner queries never initialize a worker, read role files or write its
// provider-key. Recheck after waiting on the cache and after network I/O.
func (s *Server) checkModelQuery(w http.ResponseWriter, r *http.Request, original billing.ModelConfig) bool {
	if _, _, ok := s.session(r); ok && r.Context().Err() == nil {
		m := s.manager
		m.mu.Lock()
		current := modelForBilling(m.config)
		m.mu.Unlock()
		if current == original {
			return true
		}
	}
	fail(w, 409, "登录或模型配置已变化，请刷新后重试")
	return false
}

func metadataClient(model billing.ModelConfig) (*deepseek.Client, error) {
	return deepseek.NewWithAPIKey(deepseek.Config{BaseURL: model.BaseURL, Model: model.Model, Compatible: model.Provider == "openai-compatible"}, model.APIKey)
}

func (s *Server) modelCatalogue(query func(*deepseek.Client, context.Context) ([]string, error)) http.HandlerFunc {
	return s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		model := modelForBilling(s.manager.runtimeConfig())
		client, err := metadataClient(model)
		if err != nil {
			fail(w, 400, "请先保存服务商与密钥配置")
			return
		}
		defer client.CloseIdleConnections()
		if !s.checkModelQuery(w, r, model) {
			return
		}
		ids, err := query(client, r.Context())
		if !s.checkModelQuery(w, r, model) {
			return
		}
		if err != nil {
			fail(w, 502, "暂时无法获取模型列表，请检查服务商配置")
			return
		}
		respond(w, 200, map[string]any{"items": ids, "generation_calls": 0})
	})
}

func (s *Server) modelBalance(query func(*deepseek.Client, context.Context) (deepseek.Balance, error)) http.HandlerFunc {
	return s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in struct{}
		if !decode(w, r, &in) {
			return
		}
		m := s.manager
		m.mu.Lock()
		c := cloneConfig(m.config)
		m.mu.Unlock()
		model := modelForBilling(c)
		if !billing.Official(model) {
			respond(w, 200, balanceView{State: "unsupported", Reason: "当前兼容服务商未提供统一余额接口"})
			return
		}
		if c.APIKey == "" {
			respond(w, 200, balanceView{State: "unconfigured", Reason: "请先保存服务商Key"})
			return
		}
		b := &m.balance
		b.mu.Lock()
		defer b.mu.Unlock()
		if !s.checkModelQuery(w, r, model) {
			return
		}
		id := billing.ModelID(model)
		if b.id == id && time.Since(b.at) < 30*time.Second {
			respond(w, 200, b.view)
			return
		}
		provider, err := metadataClient(model)
		view := balanceView{State: "error", Checked: time.Now().UTC(), Reason: "余额查询暂不可用"}
		if err == nil {
			var balance deepseek.Balance
			defer provider.CloseIdleConnections()
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			balance, err = query(provider, ctx)
			if err == nil {
				view.State = "ok"
				view.Reason = ""
				view.Data = &balance
			} else {
				view.Reason = balanceReason(err)
			}
		}
		if !s.checkModelQuery(w, r, model) {
			return
		}
		b.id = id
		b.at = time.Now()
		b.view = view
		respond(w, 200, view)
	})
}
func balanceReason(err error) string {
	switch err.Error() {
	case "balance_http_401", "balance_http_403":
		return "余额查询鉴权失败，请检查Key"
	case "balance_http_429":
		return "余额查询被限流，请稍后刷新"
	case "balance_unsupported":
		return "当前地址不支持官方余额查询"
	case "balance_network_failed":
		return "余额查询连接失败，请稍后刷新"
	default:
		return "余额服务返回异常，未显示为零余额"
	}
}
