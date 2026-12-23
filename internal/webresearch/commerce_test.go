package webresearch

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestMarketIdentityAndFields(t *testing.T) {
	for _, tc := range []struct{ url, platform, id string }{
		{"https://m.1688.com/offer/12345678.html?spm=foo", "1688", "12345678"},
		{"https://item.taobao.com/item.htm?id=500001&spm=ad", "taobao", "500001"},
		{"https://detail.tmall.com/item.htm?id=600001", "tmall", "600001"},
		{"https://www.alibaba.com/product-detail/Synthetic_600001.html", "alibaba", "600001"},
		{"https://item.taobao.com/item.htm?id=600001&id=500001", "", ""},
		{"https://detail.1688.com.invalid/offer/600001.html", "", ""},
		{"https://www.alibaba.com/offer/12345678.html", "", ""},
	} {
		p, id, link := market(tc.url)
		if p != tc.platform || id != tc.id || strings.Contains(link, "spm=") {
			t.Fatal(tc, p, id, link)
		}
	}
	const offer = "https://detail.1688.com/offer/1234567.html"
	const tab = "https://item.taobao.com/item.htm?id=111111"
	e := Engine{Read: mock(map[string]string{
		offer: `<title>花形配件</title><span class="shop-name">测试店</span><span class="price-range">￥1.20 - ￥2.60</span><p>20件起批</p>`,
		tab:   `<meta property="og:title" content="花形贴片"><meta property="product:price:currency" content="CNY"><meta property="product:price:amount" content="8.50"><span>运费 ¥6</span>`,
	})}
	result := e.Run(t.Context(), Request{Mode: "products", URLs: []string{offer, tab}})
	if !result.OK || result.Stats.Reads != 2 || len(result.Items) != 2 {
		t.Fatal(result)
	}
	for _, it := range result.Items {
		if it.Currency != "CNY" || it.Evidence != "detail" || it.SKU == "1234567" && (it.Price != "1.20-2.60" || it.Seller != "测试店" || it.Unit != "起批 20件") || it.SKU == "111111" && it.Price != "8.50" {
			t.Fatal(it)
		}
	}
}
func TestMarketGuards(t *testing.T) {
	const link = "https://shop.test/"
	for body, want := range map[string]string{
		`<html><body class="neterror"><div id="main-frame-error">ERR_BLOCKED_BY_CLIENT</div></body></html>`: "browser_error_page",
		`<title>访问异常页面</title>验证`:                                                                           "verification_required",
		`<title>请先登录</title>账号`:                                                                             "product_login_required",
	} {
		e := Engine{Read: mock(map[string]string{link: body})}
		r := e.Run(t.Context(), Request{Mode: "products", URLs: []string{link}, Render: "auto"})
		if r.OK || r.Error != want || r.ReadHosts != 0 || r.Stats.Browsers != 0 {
			t.Fatal(r)
		}
	}
	if blocked(link, []byte("<article>How to interpret ERR_BLOCKED_BY_CLIENT</article>")) != "" {
		t.Fatal("blocked article")
	}
	if matchesTopic("rhinestone flower patches", Item{Title: "Embroidered flower logo patch"}) || matchesTopic("彩色花朵水钻布贴", Item{Title: "彩色花朵背景图"}) || !matchesTopic("彩色花朵水钻布贴", Item{Title: "水钻鞋花辅料"}) {
		t.Fatal("category")
	}
	if dimensionCheck("配饰 3cm × 45mm", "花片 45x30mm") != "listed_size" || dimensionCheck("3 x 4cm", "4x6cm") != "size_conflict" || dimensionCheck("3 x 4cm", "2cm") != "possible_conflict" || dimensionCheck("3x4cm", "多尺寸") != "unknown" {
		t.Fatal("dimension check")
	}
}

func syntheticShape(kind string, side int) []byte {
	im := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			dx, dy := x-side/2, y-side/2
			yes := dx*dx+dy*dy < side*side/8
			if kind == "cross" {
				yes = (dx*dx < side*side/90 || dy*dy < side*side/90)
			}
			c := color.RGBA{255, 255, 255, 255}
			if yes {
				c = color.RGBA{177, 0, 0, 255}
			}
			im.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, im)
	return b.Bytes()
}

func TestVisualRankingBeforePaging(t *testing.T) {
	ref := syntheticShape("disk", 96)
	good := syntheticShape("disk", 192)
	bad := syntheticShape("cross", 96)
	q := Request{Mode: "products", Query: "test flower", Limit: 1, Candidates: 2}
	idx := sources(q)
	data := map[string]string{
		idx[0].link: `<script type="application/ld+json">[
 {"@type":"Product","name":"Test flower 1","sku":"A","url":"/a","image":"/a.png","offers":{"price":"1","priceCurrency":"USD"}},
 {"@type":"Product","name":"Test flower 2","sku":"B","url":"/b","image":"/b.png","offers":{"price":"2","priceCurrency":"USD"}},
 {"@type":"Product","name":"Test flower 3","sku":"C","url":"/c","image":"/b.png","offers":{"price":"3","priceCurrency":"USD"}}]</script>`,
		"https://www.alibaba.com/a.png": string(bad), "https://www.alibaba.com/b.png": string(good)}
	e := Engine{Read: mock(data), Scope: t.Name() + time.Now().String(), ReferenceBytes: ref}
	r := e.Run(t.Context(), q)
	if !r.OK || len(r.Items) != 1 || r.Items[0].SKU != "B" || r.Total != 3 || r.Next == nil || *r.Next != 1 || r.NextScan == nil || *r.NextScan != 2 || r.Stats.Compared != 2 || r.Stats.Images != 2 || r.Stats.Browsers != 0 || r.Stats.ModelTokens != 0 || r.Stats.Output <= 0 {
		t.Fatal(r)
	}
	q.Offset = 1
	other := e.Run(t.Context(), q)
	if !other.OK || other.Stats.Images != 0 || other.Stats.Hits < 2 || other.Items[0].SKU != "A" || *r.Items[0].Similarity <= *other.Items[0].Similarity {
		t.Fatal(other)
	}
	q.ScanOffset = 2
	q.Offset = 0
	tail := e.Run(t.Context(), q)
	if !tail.OK || tail.Items[0].SKU != "C" || tail.NextScan != nil {
		t.Fatal(tail)
	}
	e.Read = func(context.Context, string, int64, time.Duration) ([]byte, string, string, error) {
		t.Error("offline search tried network")
		return nil, "", "", context.Canceled
	}
	r = e.Run(t.Context(), Request{Mode: "products"})
	if !r.OK || r.Stats.Reads != 0 || r.Total != 3 || r.Items[0].Read || r.Items[0].Evidence != "cached_candidate" {
		t.Fatal(r)
	}
	e.Scope += "other"
	if r = e.Run(t.Context(), Request{Mode: "products"}); r.OK || r.Error != "image_index_empty" {
		t.Fatal(r)
	}
}

func TestGalleryWithoutReference(t *testing.T) {
	g := &Gallery{}
	e := Engine{Gallery: g, Read: mock(map[string]string{})}
	q := Request{Mode: "images", Query: "sample"}
	idx := sources(q)
	img := syntheticShape("disk", 70)
	e.Read = mock(map[string]string{idx[0].link: `<a m='{"t":"sample image","purl":"https://a.test/p","murl":"https://a.test/i"}'></a>`, "https://a.test/i": string(img)})
	r := e.Run(t.Context(), q)
	b, _ := json.Marshal(g)
	if !r.OK || len(g.Rows) != 1 || bytes.Contains(b, []byte("data:image")) {
		t.Fatal(r)
	}
	var restored Gallery
	if err := json.Unmarshal(b, &restored); err != nil {
		t.Fatal(err)
	}
	e = Engine{Gallery: &restored, ReferenceBytes: img}
	r = e.Run(t.Context(), Request{Mode: "images"})
	if !r.OK || *r.Items[0].Similarity != 100 || r.Stats.Reads != 0 {
		t.Fatal(r)
	}
	restored.Rows[0].Until = time.Now().Add(-time.Minute)
	if e.Run(t.Context(), Request{Mode: "images"}).OK {
		t.Fatal("expired gallery")
	}
}
func TestMarketLongCategoryFallback(t *testing.T) {
	q := Request{Mode: "products", Query: "large copper table lamp"}
	src := sources(q)[0]
	short := sources(Request{Mode: "products", Query: "copper table"})[0]
	data := map[string]string{src.link: "<title>No listings</title>", short.link: `<script type="application/ld+json">{"@type":"Product","name":"Copper table lamp","sku":"A","url":"/a","offers":{"price":"1","priceCurrency":"USD"}}</script>`}
	e := Engine{Read: mock(data)}
	r := e.Run(t.Context(), q)
	if !r.OK || r.Total != 1 || r.Stats.Reads != 5 || r.Stats.Calls != 1 {
		t.Fatal(r)
	}
	data[src.link] = "<title>安全验证</title>"
	if r = e.Run(t.Context(), q); r.OK || r.Stats.Reads != 4 {
		t.Fatal(r)
	}
}
func TestMultipleQueriesAndAccounting(t *testing.T) {
	q := Request{Mode: "products", Query: "copper lamps", Queries: []string{"copper lamps", "iron lamps"}}
	data := map[string]string{}
	for i, term := range []string{"copper lamps", "iron lamps"} {
		src := sources(Request{Query: term, Mode: "products"})
		data[src[2].link] = `<h3><a href="https://shop.test/` + string(rune('a'+i)) + `">` + term + `</a></h3>`
	}
	zero := 0
	q.Detail = &zero
	e := Engine{Read: mock(data)}
	r := e.Run(t.Context(), q)
	if !r.OK || r.Total != 2 || r.Stats.Reads != 6 || r.Stats.Calls != 1 || r.Stats.Input == 0 {
		t.Fatal(r)
	}
}
