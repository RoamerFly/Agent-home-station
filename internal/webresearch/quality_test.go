package webresearch

import (
	"context"
	"testing"
	"time"
)

func TestResearchSpecializedResults(t *testing.T) {
	q := Request{Mode: "news", Query: "更新"}
	src := sources(q)
	engine := Engine{Read: mock(map[string]string{
		src[1].link: `<li data-from="news" data-url="https://news.test/item"><a href="https://news.test/item" title="今日更新"><p class="summary">资料</p></a></li>`,
	})}
	got := engine.Run(t.Context(), q)
	if !got.OK || len(got.Items) != 1 || got.Items[0].Summary != "资料" {
		t.Fatal(got)
	}
	for _, mode := range []string{"policy", "patents", "papers"} {
		if specialized(Request{Mode: mode}, Item{URL: "https://example.test/encyclopedia"}) {
			t.Fatal(mode)
		}
	}
	if !specialized(Request{Mode: "patents"}, Item{URL: "https://patents.google.com/patent/US1"}) {
		t.Fatal("patent")
	}
}

func TestResearchPricesAndContinuation(t *testing.T) {
	q := Request{Mode: "products", Query: "canvas bags", Limit: 1}
	idx := sources(q)
	const offer = "https://shop.test/offer"
	engine := Engine{Read: mock(map[string]string{
		idx[2].link: `<h3><a href="https://shop.test/offer">Canvas bags</a></h3>`,
		offer:       `<script type="application/ld+json">{"@type":"ItemList","itemListElement":[{"item":{"@type":"Product","name":"Canvas bags","offers":[{"lowPrice":"12","highPrice":"10","priceCurrency":"USD"},{"price":"8","priceCurrency":"USD"}]}}]}</script>`,
	})}
	r := engine.Run(t.Context(), q)
	if !r.OK || r.Next == nil || r.Items[0].Price != "8" || !r.Items[0].Read {
		t.Fatal(r)
	}
	zero := 0
	q.Detail = &zero
	if row := engine.Run(t.Context(), q); row.Total != 1 || row.Items[0].Price != "" {
		t.Fatal(row)
	}
	q.Detail = nil
	q.Offset = *r.Next
	if r = engine.Run(t.Context(), q); !r.OK || r.Items[0].Price != "10-12" {
		t.Fatal(r)
	}
	q = Request{Mode: "products", URLs: []string{offer}}
	engine.Read = mock(map[string]string{offer: "<main>Offers pending</main>"})
	if r = engine.Run(t.Context(), q); !r.OK || !r.Partial || r.Sources[1].Error != "no_public_price" {
		t.Fatal(r)
	}
}

func TestResearchPagesAndLogin(t *testing.T) {
	const target = "https://shop.test/p"
	engine := Engine{Read: mock(map[string]string{
		target:       `<main>one</main><a rel="next" href="/p2"></a>`,
		target + "2": `<main>two</main><a rel="next" href="https://foreign.test/"></a>`,
	})}
	q := Request{Mode: "page", URLs: []string{target}, Pages: 5}
	if r := engine.Run(t.Context(), q); r.Total != 2 || r.Partial || len(browserGate) != 0 {
		t.Fatal(r)
	}
	engine.Read = mock(map[string]string{target: `<a id="a-link" href="//login.alibaba.com/">login</a>`})
	if r := engine.Run(t.Context(), q); r.OK || r.Error != "product_login_required" {
		t.Fatal(r)
	}
}

func TestBrowserInFlightCancel(t *testing.T) {
	if browserPath() == "" {
		t.Skip("browser unavailable")
	}
	const target = "https://shop.test/p"
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	started := make(chan struct{}, 1)
	e := Engine{Read: func(ctx context.Context, u string, _ int64, _ time.Duration) ([]byte, string, string, error) {
		if u == target {
			return []byte(`<script src="/waiting.js"></script>`), "text/html", u, nil
		}
		started <- struct{}{}
		cancel()
		return nil, "", "", context.Canceled
	}}
	r := e.Run(ctx, Request{Mode: "page", URLs: []string{target}, Render: "browser"})
	if len(started) == 0 || r.OK || r.Error != "request_cancelled" || len(browserGate) != 0 {
		t.Fatal(r, len(started))
	}
}
