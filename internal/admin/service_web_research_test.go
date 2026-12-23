package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestWebUsageSummary(t *testing.T) {
	if got := webUsageSummary(`{"job":{"result":{"stats":{"tool_calls":1,"reads":12,"compared":7,"estimated_input_tokens":56,"estimated_output_tokens":1200},"url":"private"}}}`); !strings.Contains(got, "读取 12") || !strings.Contains(got, "1200 Token") || strings.Contains(got, "private") {
		t.Fatal(got)
	}
	if got := webUsageSummary(`{"reused":true,"stats":{"tool_calls":1,"reads":12,"estimated_output_tokens":19}}`); strings.Contains(got, "12") || !strings.Contains(got, "复用") {
		t.Fatal(got)
	}
}

func TestWebOfficialShortEvidence(t *testing.T) {
	raw := json.RawMessage(`{"results":[{"title":"Test","url":"https://example.test/item","summary":"long","snippet":"short","rerank_score":2.4,"site_name":null,"site_icon":null,"date":null,"authority":4,"content":""}]}`)
	e, err := deepSeekEvidenceFromReply("Test", raw)
	if err != nil || len(e.Items) != 1 || e.Items[0].Summary != "short" {
		t.Fatal(e, err)
	}
}
func TestWebResearchBoundAndGuarded(t *testing.T) {
	p, j, cap := publicWebSearchFixture(t)
	j.Tool = "web.research"
	cap.ID = j.Tool
	j.Arguments = json.RawMessage(`{"mode":"page","urls":["https://example.test/page"],"refresh":true}`)
	policy := servicePluginPolicy{p: p, observed: map[string]bool{}, read: func(ctx context.Context, u string, _ int64, _ time.Duration) ([]byte, string, string, error) {
		if u != "https://example.test/page" {
			return nil, "", "", context.Canceled
		}
		return []byte("<main>fixture</main>"), "text/html", u, nil
	}}
	if _, err := policy.Service(t.Context(), j, cap, "wechat/http_read", json.RawMessage(`{"research":true,"url":"https://other.test/"}`)); err == nil {
		t.Fatal("unbound input")
	}
	raw, err := policy.Service(t.Context(), j, cap, "wechat/http_read", json.RawMessage(`{"research":true}`))
	if err != nil || !strings.Contains(string(raw), "fixture") {
		t.Fatal(err, string(raw))
	}
	if _, err := policy.Validate(t.Context(), j, cap, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := policy.Validate(t.Context(), j, cap, json.RawMessage(strings.ReplaceAll(string(raw), "fixture", "changed"))); err == nil {
		t.Fatal("altered")
	}
}
