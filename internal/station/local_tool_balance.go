package station

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/websession"
)

func (s *localProjectTools) toolBalanceHandler(owner *websession.Store, query func(*deepseek.Client, context.Context) (deepseek.Balance, error)) http.HandlerFunc {
	return owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		if id != "media-understanding" && id != "web-search" {
			websession.Fail(w, 404, "该工具没有余额查询接口")
			return
		}
		record, err := s.home.identity.Read()
		if err != nil || record.LocalOwner == nil {
			websession.Fail(w, 409, "本机身份暂不可读")
			return
		}
		host, err := s.forFish(record.FishID)
		if err != nil {
			websession.Fail(w, 409, "本机工具状态不可读")
			return
		}
		permission := "model.invoke"
		if id == "web-search" {
			permission = "network"
		}
		installed, err := host.store.Installed(r.Context(), id)
		if err != nil || !installed.Enabled || installed.Removed || !slices.Contains(installed.Permissions, permission) {
			websession.Fail(w, 409, "请先安装、授权并启用此工具")
			return
		}
		config, err := host.store.ConfigurationForExecution(r.Context(), id)
		if err != nil {
			websession.Fail(w, 409, "请先完成公共工具配置并启用工具")
			return
		}
		endpoint, model, key := balanceCredentials(id, config)
		if !officialToolBalanceEndpoint(endpoint) || key == "" {
			websession.Fail(w, 409, "此服务未提供可用的模型 Key 余额接口")
			return
		}
		client, err := deepseek.NewWithAPIKey(deepseek.Config{BaseURL: "https://api.deepseek.com", Model: model}, key)
		if err != nil {
			websession.Fail(w, 409, "余额查询凭据不可用")
			return
		}
		defer client.CloseIdleConnections()
		// Avoid sending stale credentials after reconfiguration, and withhold a late
		// balance if the requesting session, owner, package or key changed in flight.
		current := func() bool {
			if _, _, ok := owner.Lookup(r); !ok {
				return false
			}
			identity, err := s.home.identity.Read()
			if err != nil || identity.FishID != record.FishID || identity.LocalOwner == nil || *identity.LocalOwner != *record.LocalOwner {
				return false
			}
			item, err := host.store.Installed(r.Context(), id)
			if err != nil || item.Removed || !item.Enabled || item.Revision != installed.Revision || item.Digest != installed.Digest || !slices.Contains(item.Permissions, permission) {
				return false
			}
			cfg, err := host.store.Configuration(r.Context(), id)
			return err == nil && cfg.Revision == config.Revision
		}
		if !current() {
			websession.Fail(w, 409, "登录或工具配置已变化，请刷新后重试")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		result, err := query(client, ctx)
		if !current() {
			websession.Fail(w, 409, "登录或工具配置已变化，请刷新后重试")
			return
		}
		if err != nil || ctx.Err() != nil {
			websession.Fail(w, 502, "余额查询暂不可用")
			return
		}
		websession.Respond(w, 200, result)
	})
}

func officialToolBalanceEndpoint(endpoint string) bool {
	const base = "https://api.deepseek.com"
	switch endpoint {
	case base, base + "/", base + "/v1", base + "/v1/", base + "/chat/completions", base + "/v1/chat/completions":
		return true
	}
	return false
}

func balanceCredentials(id string, configuration pluginhost.RuntimeConfiguration) (endpoint, model, key string) {
	value := func(field string) string { var v string; _ = json.Unmarshal(configuration.Values[field], &v); return v }
	if id == "web-search" {
		if value("search_backend") == "deepseek" {
			return "https://api.deepseek.com", "deepseek-flash", value("search_key")
		}
		return "", "", ""
	}
	if id == "media-understanding" {
		return value("vision_endpoint"), value("vision_model"), value("vision_key")
	}
	return "", "", ""
}
