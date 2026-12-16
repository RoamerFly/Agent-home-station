package mcptools

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
)

// Inspect decoded strings before a server reply becomes a plugin observation,
// a cached list page, a durable result, or model input. Keep clean frames and
// numeric lexemes intact. Never rewrite routing, schema constraints or media.
var errPrivateMCPResult = errors.New("MCP response contains protected connection data")

func privateMCPValues(c ServerConfig, sessions ...string) []string {
	var values []string
	add := func(value string) {
		if v := strings.TrimSpace(value); v != "" {
			values = append(values, v)
		}
	}
	for _, v := range sessions {
		add(v)
	}
	add(c.URL)
	credentialKey := func(k string) bool {
		k = strings.ToLower(k)
		if k == "key" || k == "auth" || k == "session" || strings.HasSuffix(k, "_key") {
			return true
		}
		for _, part := range []string{"token", "secret", "password", "passwd", "credential", "authorization", "api_key", "apikey", "api-key", "signature", "session_id", "sessionid", "cookie"} {
			if strings.Contains(k, part) {
				return true
			}
		}
		return false
	}
	if u, err := url.Parse(c.URL); err == nil {
		for k, vs := range u.Query() {
			if credentialKey(k) {
				for _, v := range vs {
					add(v)
				}
			}
		}
	}
	for k, v := range c.Env {
		if credentialKey(k) {
			add(v)
		}
	}
	for k, v := range c.Headers {
		switch strings.ToLower(k) {
		case "accept", "accept-language", "content-type", "user-agent", "mcp-protocol-version":
			continue
		case "authorization", "proxy-authorization":
			if parts := strings.Fields(v); len(parts) == 2 {
				add(parts[1])
			}
		case "cookie":
			for _, cookie := range strings.Split(v, ";") {
				if _, value, ok := strings.Cut(cookie, "="); ok {
					add(strings.Trim(strings.TrimSpace(value), `"`))
				}
			}
		}
		add(v)
	}
	slices.SortFunc(values, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return slices.Compact(values)
}

func protectMCPResult(c ServerConfig, raw json.RawMessage, sessions ...string) (json.RawMessage, error) {
	values := privateMCPValues(c, sessions...)
	if len(values) == 0 {
		return raw, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	object, err := pluginStreamJSONValue(decoder)
	if err != nil {
		return nil, errPrivateMCPResult
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errPrivateMCPResult
	}
	var pairs []string
	for _, v := range values {
		pairs = append(pairs, v, "[已隐藏]")
	}
	mask := strings.NewReplacer(pairs...)
	changed := false
	var walk func(any, string) (any, error)
	walk = func(item any, key string) (any, error) {
		switch v := item.(type) {
		case map[string]any:
			for field, child := range v {
				if mask.Replace(field) != field {
					return nil, errPrivateMCPResult
				}
				clean, e := walk(child, field)
				if e != nil {
					return nil, e
				}
				v[field] = clean
			}
		case []any:
			for i, child := range v {
				clean, e := walk(child, key)
				if e != nil {
					return nil, e
				}
				v[i] = clean
			}
		case string:
			if key == "data" || key == "blob" {
				if data, e := base64.StdEncoding.Strict().DecodeString(v); e == nil {
					for _, secret := range values {
						if bytes.Contains(data, []byte(secret)) {
							return nil, errPrivateMCPResult
						}
					}
				}
			}
			if clean := mask.Replace(v); clean != v {
				switch key {
				case "text", "description", "title", "message", "examples", "example":
					changed = true
					return clean, nil
				default:
					return nil, errPrivateMCPResult
				}
			}
		}
		return item, nil
	}
	if _, err := walk(object, ""); err != nil {
		return nil, err
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(object)
}

// Old checkpoints may predate response filtering. Refuse the whole checkpoint
// before pagination rather than accepting a different version of signed data.
func CheckStoredMCPResult(c ServerConfig, raw json.RawMessage) error {
	safe, err := protectMCPResult(c, raw)
	if err != nil || !bytes.Equal(raw, safe) {
		return errPrivateMCPResult
	}
	return nil
}

// CheckStoredMCPMedia verifies a decoded media block from an older checkpoint.
func CheckStoredMCPMedia(c ServerConfig, data []byte, mime string) error {
	for _, v := range privateMCPValues(c) {
		if bytes.Contains(data, []byte(v)) || strings.Contains(mime, v) {
			return errPrivateMCPResult
		}
	}
	return nil
}
