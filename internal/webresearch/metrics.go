package webresearch

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Reads count guarded reader invocations, not HTTP redirects or internal retries.
type Stats struct {
	Calls       int   `json:"tool_calls"`
	Reads       int64 `json:"reads"`
	Hits        int64 `json:"cache_hits,omitempty"`
	Browsers    int64 `json:"browsers"`
	Images      int64 `json:"image_reads,omitempty"`
	Compared    int   `json:"compared,omitempty"`
	Scan        int   `json:"candidate_limit,omitempty"`
	Limit       int   `json:"limit"`
	Millis      int64 `json:"elapsed_ms"`
	ModelTokens int   `json:"model_tokens"`
	Input       int   `json:"estimated_input_tokens"`
	Output      int   `json:"estimated_output_tokens"`
}
type counters struct{ reads, hits, browsers, images atomic.Int64 }
type meterKey struct{}

func meter(ctx context.Context) *counters { return ctx.Value(meterKey{}).(*counters) }

// Offline heuristic for mixed URL/JSON and CJK text. No tokenizer service.
func estimate(v any) int {
	b, _ := json.Marshal(v)
	n := utf8.RuneCount(b)
	return (len(b) + n + 4) / 5
}
func (e Engine) Run(parent context.Context, q Request) (r Result) {
	start := time.Now()
	m := new(counters)
	ctx := context.WithValue(parent, meterKey{}, m)
	input := estimate(q)
	r = e.run(ctx, q)
	r.explainAccess()
	r.Stats.Calls = 1
	r.Stats.Reads = m.reads.Load()
	r.Stats.Hits = m.hits.Load()
	r.Stats.Browsers = m.browsers.Load()
	r.Stats.Images = m.images.Load()
	r.Stats.Millis = time.Since(start).Milliseconds()
	r.Stats.Input = input
	r.Stats.Output = estimate(r)
	return r
}
