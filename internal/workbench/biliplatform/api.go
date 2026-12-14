package biliplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	ReplyAdd         = "/x/v2/reply/add"
	ReplyAction      = "/x/v2/reply/action"
	ReplyDelete      = "/x/v2/reply/del"
	maxResponseBytes = 8 << 20
)

var (
	ErrIncomplete = errors.New("B 站响应不完整或格式无效")
	ErrUnverified = errors.New("未收到与本次操作一致的回执，请先在 B 站核对结果")
)

type ResponseError struct {
	Code, HTTPStatus    int
	Message, RetryAfter string
}

func (e *ResponseError) Error() string {
	if e.HTTPStatus != 0 {
		return fmt.Sprintf("B站接口 HTTP %d", e.HTTPStatus)
	}
	return fmt.Sprintf("B站返回 %d：%s", e.Code, e.Message)
}

func RateLimit(err error) *ResponseError {
	var e *ResponseError
	if errors.As(err, &e) && (e.HTTPStatus == http.StatusPreconditionFailed || e.HTTPStatus == http.StatusTooManyRequests) {
		return e
	}
	return nil
}

// RetryUntil preserves the host's own minimum wait and any longer server delay.
func RetryUntil(now, until time.Time, hint string) time.Time {
	if seconds, err := strconv.ParseUint(hint, 10, 32); err == nil {
		if d := now.Add(time.Duration(seconds) * time.Second); d.After(until) {
			return d
		}
	} else if d, err := http.ParseTime(hint); err == nil && d.After(until) {
		return d
	}
	return until
}

func CommentsClosed(err error) bool {
	var e *ResponseError
	return errors.As(err, &e) && (e.Code == 12002 || e.Code == 12061)
}
func TargetMissing(err error) bool {
	var e *ResponseError
	return errors.As(err, &e) && (e.Code == 12006 || e.Code == 12022)
}

// Prepare the form before the host reserves a write. The caller alone chooses
// a session and provides the client, backoff, authorization and receipt store.
func NewRequest(ctx context.Context, path string, q url.Values, cookie string, post bool) (*http.Request, error) {
	var body io.Reader
	endpoint := "https://api.bilibili.com" + path
	method := http.MethodGet
	if post {
		method = http.MethodPost
		body = strings.NewReader(q.Encode())
	} else {
		endpoint += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil || req.URL.Host != "api.bilibili.com" || req.URL.User != nil || !strings.HasPrefix(path, "/") {
		return nil, errors.New("B 站请求无效")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Origin", "https://www.bilibili.com")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if post {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.GetBody = nil
	}
	return req, nil
}

// Raw is also used for binary danmaku segments. Never return a truncated body.
func Raw(client *http.Client, req *http.Request) ([]byte, error) {
	res, err := client.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		return nil, errors.New("B站连接失败，请检查连接。若已提交互动，请先核对原操作结果")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, &ResponseError{HTTPStatus: res.StatusCode, RetryAfter: res.Header.Get("Retry-After")}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil || len(raw) > maxResponseBytes {
		return nil, ErrIncomplete
	}
	return raw, nil
}

func Decode(raw []byte) (map[string]any, error) {
	var env struct {
		Code    *int           `json:"code"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&env) != nil || env.Code == nil || dec.Decode(new(any)) != io.EOF {
		return nil, ErrIncomplete
	}
	if *env.Code != 0 {
		return env.Data, &ResponseError{Code: *env.Code, Message: env.Message}
	}
	return env.Data, nil
}

func String(v any) string                      { return biliString(v) }
func ID(row map[string]any, key string) string { return biliCommentID(row, key) }

// IDs can exceed JavaScript's integer precision. Send platform numbers as strings.
func Wire(v any) any {
	switch x := v.(type) {
	case json.Number:
		return string(x)
	case map[string]any:
		for k, v := range x {
			x[k] = Wire(v)
		}
	case []any:
		for i, v := range x {
			x[i] = Wire(v)
		}
	}
	return v
}
