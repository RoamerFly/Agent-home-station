package comfyui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
)

// QueueIdle is deliberately independent of station jobs. Other local clients
// can use the same server. Do not record or return any of their prompt data.
func (c *Client) QueueIdle(ctx context.Context) bool {
	status, body, err := c.request(ctx, http.MethodGet, "/queue", nil, maxJSONBytes)
	if err != nil || status != http.StatusOK || !json.Valid(body) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		name, err := d.Token()
		if err != nil || name != "queue_pending" && name != "queue_running" {
			return false
		}
		key := name.(string)
		if seen[key] {
			return false
		}
		seen[key] = true
		if begin, err := d.Token(); err != nil || begin != json.Delim('[') || d.More() {
			return false
		}
		if end, err := d.Token(); err != nil || end != json.Delim(']') {
			return false
		}
	}
	return len(seen) == 2
}
