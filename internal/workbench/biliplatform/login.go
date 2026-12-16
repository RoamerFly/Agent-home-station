// Package biliplatform shares Bilibili login and browsing between Windows hosts.
package biliplatform

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/skip2/go-qrcode"
)

type QRLogin struct {
	ID, Binding, Key string
	Expires          time.Time
	Jar              *cookiejar.Jar
	PNG              []byte
}

func passport(ctx context.Context, client *http.Client, pending *QRLogin, path string, q url.Values) (map[string]any, error) {
	endpoint := "https://passport.bilibili.com/x/passport-login/web/qrcode/" + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	for _, cookie := range pending.Jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("B站扫码登录连接失败，请重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("B站扫码登录服务暂不可用")
	}
	pending.Jar.SetCookies(req.URL, resp.Cookies())
	var env struct {
		Code *int           `json:"code"`
		Data map[string]any `json:"data"`
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	decoder.UseNumber()
	if decoder.Decode(&env) != nil || env.Code == nil || *env.Code != 0 || env.Data == nil {
		return nil, errors.New("B站扫码登录返回异常，请重新生成二维码")
	}
	return env.Data, nil
}

func Login(ctx context.Context, client *http.Client, current **QRLogin, action, loginID, binding string, save func(string) (any, error)) (any, error) {
	if binding == "" {
		return nil, errors.New("本机登录已失效，请重新打开工作台")
	}
	if action == "login_begin" {
		jar, _ := cookiejar.New(nil)
		pending := &QRLogin{ID: uuid.NewString(), Binding: binding, Jar: jar, Expires: time.Now().Add(180 * time.Second)}
		data, err := passport(ctx, client, pending, "generate", nil)
		if err != nil {
			return nil, err
		}
		target, err := url.Parse(biliString(data["url"]))
		key := biliString(data["qrcode_key"])
		if err != nil || target.Scheme != "https" || (target.Hostname() != "passport.bilibili.com" && target.Hostname() != "account.bilibili.com") || key == "" {
			return nil, errors.New("B站二维码地址无效")
		}
		pending.PNG, err = qrcode.Encode(target.String(), qrcode.Medium, 256)
		if err != nil {
			return nil, errors.New("二维码绘制失败")
		}
		pending.Key = key
		*current = pending
		return map[string]any{"state": "awaiting_scan", "login_id": pending.ID, "qr_url": "/api/local/apps/bilibili/workbench/qr/" + pending.ID, "expires_at": pending.Expires.UTC().Format(time.RFC3339)}, nil
	}
	pending := *current
	if pending == nil || pending.ID != loginID || pending.Binding != binding {
		return nil, errors.New("本次扫码登录已结束，请重新生成二维码")
	}
	if action == "login_cancel" {
		*current = nil
		return map[string]any{"state": "cancelled"}, nil
	}
	if action != "login_poll" {
		return nil, errors.New("未知扫码登录操作")
	}
	if time.Now().After(pending.Expires) {
		*current = nil
		return map[string]any{"state": "expired"}, nil
	}
	data, err := passport(ctx, client, pending, "poll", url.Values{"qrcode_key": {pending.Key}})
	if err != nil {
		return nil, err
	}
	switch biliString(data["code"]) {
	case "86101":
		return map[string]any{"state": "awaiting_scan"}, nil
	case "86090":
		return map[string]any{"state": "awaiting_confirmation"}, nil
	case "86038":
		*current = nil
		return map[string]any{"state": "expired"}, nil
	case "0":
		endpoint, _ := url.Parse("https://api.bilibili.com/")
		parts := []string{}
		for _, cookie := range pending.Jar.Cookies(endpoint) {
			parts = append(parts, cookie.Name+"="+cookie.Value)
		}
		cookie := strings.Join(parts, "; ")
		result, err := save(cookie)
		if err != nil {
			return nil, err
		}
		account, _ := result.(map[string]any)
		if account["logged_in"] != true {
			return nil, errors.New("扫码凭据尚未完成账号校验，请重试")
		}
		*current = nil
		account["state"] = "logged_in"
		return account, nil
	default:
		return nil, errors.New("B站扫码状态异常，请重新生成二维码")
	}
}
func biliString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return string(x)
	}
	return ""
}
