package webresearch

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mock(data map[string]string) Reader {
	return func(ctx context.Context, link string, _ int64, _ time.Duration) ([]byte, string, string, error) {
		doc, ok := data[link]
		if !ok {
			return nil, "", "", context.DeadlineExceeded
		}
		return []byte(doc), "text/html", link, nil
	}
}
func TestJoint(t *testing.T) {
	q := Request{Query: "tote", Mode: "research", Limit: 1}
	src := sources(q)
	const target = "https://example.test/bag"
	e := Engine{Read: mock(map[string]string{src[0].link: `<rss><channel><item><title>Tote bags</title><link>https://example.test/bag?utm_source=ad</link></item><item><title>unrelated</title><link>https://example.test/unrelated</link></item></channel></rss>`, src[1].link: `<h3><a href="https://example.test/bag">Tote bag</a></h3><h3><a href="https://another.test/bag">Tote</a></h3>`, target + "?utm_source=ad": `<title>Tote</title><article>Tote made of canvas</article>`, target: `<title>Tote</title><article>Tote made of canvas</article>`})}
	r := e.Run(t.Context(), q)
	if !r.OK || r.Total != 2 || r.Next == nil || *r.Next != 1 || !r.Items[0].Read || len(r.Items[0].Sources) != 3 || !r.Partial || r.ReadHosts != 1 {
		t.Fatal(r)
	}
}
func TestBudget(t *testing.T) {
	const u = "https://news.test/story"
	var calls atomic.Int32
	e := Engine{Scope: t.Name(), Read: func(_ context.Context, link string, _ int64, _ time.Duration) ([]byte, string, string, error) {
		calls.Add(1)
		return []byte(`<title>Daily</title><time datetime="2026-12-22"></time><p>早间消息已更新</p>`), "text/html", link, nil
	}}
	q := Request{Mode: "page", URLs: []string{u}, Excerpt: 3, Since: "2026-12-20", Site: "news.test"}
	for i := 0; i < 2; i++ {
		r := e.Run(t.Context(), q)
		if !r.OK || r.Items[0].Summary != "早间消…" || r.Sources[0].Cached != (i == 1) {
			t.Fatal(r)
		}
	}
	e.Scope += "other"
	e.Run(t.Context(), q)
	q.Refresh = true
	e.Run(t.Context(), q)
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
	q.Until = "2026-12-21"
	if e.Run(t.Context(), q).OK {
		t.Fatal("date filter")
	}
	q.Site = "other.test"
	q.Until = ""
	if e.Run(t.Context(), q).OK {
		t.Fatal("domain filter")
	}
	q.URLs = []string{"file:///tmp"}
	if e.Run(t.Context(), q).Error != "invalid_research_arguments" {
		t.Fatal("invalid URL")
	}
}
func TestImageAndOffers(t *testing.T) {
	const pageURL = "https://example.test/item"
	pic := func(c color.Color) string {
		var b bytes.Buffer
		im := image.NewRGBA(image.Rect(0, 0, 1, 1))
		im.Set(0, 0, c)
		_ = png.Encode(&b, im)
		return b.String()
	}
	red := pic(color.RGBA{255, 0, 0, 255})
	e := Engine{ReferenceBytes: []byte(red), Read: mock(map[string]string{
		pageURL:                    `<script type="application/ld+json">[{"@type":"Product","name":"Bag","sku":"one","size":"M","image":"/blue","offers":{"price":"2.00","priceCurrency":"USD","seller":{"name":"Blue"}}},{"@type":"Product","name":"Bag","sku":"two","image":"/red","offers":{"price":"8","priceCurrency":"USD","availability":"InStock"}}]</script>`,
		"https://example.test/red": red, "https://example.test/blue": pic(color.RGBA{0, 0, 255, 255})})}
	r := e.Run(t.Context(), Request{Mode: "products", URLs: []string{pageURL}})
	if !r.OK || len(r.Items) != 2 || r.Items[0].SKU != "two" || *r.Items[0].Similarity != 100 || r.Items[1].Seller != "Blue" {
		t.Fatal(r)
	}
	e.ReferenceBytes = nil
	if e.Run(t.Context(), Request{Mode: "products", URLs: []string{pageURL}}).Items[0].SKU != "one" {
		t.Fatal("price ordering")
	}
}
func TestBrowserRead(t *testing.T) {
	if browserPath() == "" {
		t.Skip("browser unavailable")
	}
	const target = "https://shop.test/app"
	var calls atomic.Int32
	e := Engine{Read: func(ctx context.Context, link string, _ int64, _ time.Duration) ([]byte, string, string, error) {
		calls.Add(1)
		if link != target {
			return nil, "", "", context.Canceled
		}
		return []byte(`<main id="root"></main><script>document.getElementById("root").textContent="Dynamic result";fetch("https://foreign.test/blocked").catch(()=>{})</script>`), "text/html", target, nil
	}}
	q := Request{Mode: "page", URLs: []string{target}, Timeout: 12}
	if e.Run(t.Context(), q).OK {
		t.Fatal("static shell")
	}
	q.Render = "auto"
	q.Scroll = 1
	q.Expand = true
	r := e.Run(t.Context(), q)
	if !r.OK || !r.Items[0].Rendered || !strings.Contains(r.Items[0].Summary, "Dynamic result") || calls.Load() != 2 {
		t.Fatal(r, calls.Load())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if e.Run(ctx, q).OK || len(browserGate) != 0 {
		t.Fatal("browser leak")
	}
}
func TestSources(t *testing.T) {
	for _, mode := range strings.Fields("news policy patents docs business papers media images products") {
		q := Request{Mode: mode, Query: "canvas bag", Region: "CN", Language: "zh"}
		if !q.defaults() || len(sources(q)) == 0 {
			t.Fatal(q)
		}
	}
	rows := papers([]byte(`{"message":{"items":[{"title":["Text"],"URL":"https://doi.org/123","DOI":"123","published":{"date-parts":[[2026,12,20]]}}]}}`))
	if len(rows) != 1 || rows[0].Date != "2026-12-20" {
		t.Fatal(rows)
	}

}
