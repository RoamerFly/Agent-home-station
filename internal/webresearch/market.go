package webresearch

import (
	"golang.org/x/net/html"
	"net/url"
	"regexp"
	"strings"
)

var offerPath = regexp.MustCompile(`^/(?:shop/m/)?offer/([0-9]{5,24})\.html$`)
var numericID = regexp.MustCompile(`^[0-9]{5,24}$`)
var aliPath = regexp.MustCompile(`^/product-detail/[A-Za-z0-9_-]+_([0-9]{5,24})\.html$`)
var amount = regexp.MustCompile(`^[0-9]+(?:\.[0-9]{1,4})?$`)
var priceText = regexp.MustCompile(`[¥￥]\s*([0-9]+(?:\.[0-9]{1,4})?)(?:\s*[-~至]\s*[¥￥]?\s*([0-9]+(?:\.[0-9]{1,4})?))?`)
var minOrder = regexp.MustCompile(`(?:起批量|起订量|起订|起批)\s*[:：]?\s*([0-9]+[个件双套包只片])|([0-9]+[个件双套包只片])起批`)

// Only a platform's own detail route identifies an offer. In particular an
// international Alibaba ID must never be turned into a 1688 offer by guessing.
func market(raw string) (platform, id, canonical string) {
	u, err := url.Parse(raw)
	if err != nil || !valid(raw) || u.Port() != "" || u.RawPath != "" {
		return
	}
	h := strings.ToLower(u.Hostname())
	switch {
	case accepts(h, "1688.com"):
		if m := offerPath.FindStringSubmatch(u.Path); m != nil {
			return "1688", m[1], "https://detail.1688.com/offer/" + m[1] + ".html"
		}
	case h == "item.taobao.com" || h == "detail.tmall.com" || h == "item.taobao.hk" || h == "item.m.taobao.com" || h == "detail.m.tmall.com":
		n := u.Query()["id"]
		if len(n) == 1 && numericID.MatchString(n[0]) && (u.Path == "/item.htm" || u.Path == "/item.htm/") {
			if strings.Contains(h, "tmall.com") {
				return "tmall", n[0], "https://detail.tmall.com/item.htm?id=" + n[0]
			}
			return "taobao", n[0], "https://item.taobao.com/item.htm?id=" + n[0]
		}
	case h == "www.alibaba.com" || h == "m.alibaba.com":
		if m := aliPath.FindStringSubmatch(u.Path); m != nil {
			return "alibaba", m[1], "https://www.alibaba.com" + u.Path
		}
	}
	return
}

func domestic(root *html.Node, base string) []Item {
	platform, id, link := market(base)
	if platform == "" || platform == "alibaba" {
		return nil
	}
	it := Item{URL: link, SKU: id, Read: true, Evidence: "detail"}
	var currency, price string
	walk(root, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return true
		}
		if n.Data == "title" && it.Title == "" {
			it.Title = text(n)
		}
		if n.Data == "meta" {
			k := attr(n, "property")
			if k == "" {
				k = attr(n, "itemprop")
			}
			v := attr(n, "content")
			switch strings.ToLower(k) {
			case "og:title":
				it.Title = v
			case "og:image", "image":
				it.Image = absolute(base, v)
			case "product:price:amount", "og:price:amount", "price":
				price = v
			case "product:price:currency", "og:price:currency", "pricecurrency":
				currency = strings.ToUpper(v)
			case "og:product:shop", "seller":
				it.Seller = v
			}
		}
		if n.Data == "script" || n.Data == "style" || n.Data == "nav" || n.Data == "footer" {
			return false
		}
		class := strings.ToLower(attr(n, "class"))
		if it.Seller == "" && (strings.Contains(class, "shop-name") || strings.Contains(class, "company-name")) {
			it.Seller = clip(text(n), 80)
		}
		if it.Price == "" && (strings.Contains(class, "price-text") || strings.Contains(class, "price-value") || attr(n, "id") == "J_StrPrice" || strings.Contains(class, "price-range")) {
			if m := priceText.FindStringSubmatch(text(n)); m != nil {
				it.Price = m[1]
				if m[2] != "" {
					it.Price += "-" + m[2]
				}
				it.Currency = "CNY"
			}
		}
		return true
	})
	if amount.MatchString(price) && (currency == "CNY" || currency == "RMB") {
		it.Price = price
		it.Currency = "CNY"
	}
	if m := minOrder.FindStringSubmatch(text(root)); m != nil {
		it.Unit = "起批 " + m[1] + m[2]
	}
	if it.Title == "" || it.Price == "" && it.Image == "" {
		return nil
	}
	return []Item{it}
}

// Check meaningful category terms, not generic adjectives such as "colourful".
func matchesTopic(query string, it Item) bool {
	if query == "" {
		return true
	}
	q := strings.ToLower(query)
	body := strings.ToLower(it.Title + " " + it.Summary)
	groups := [][]string{
		{"水钻", "烫钻", "满钻", "钻花", "rhinestone", "crystal"},
		{"花朵", "鞋花", "花形", "花型", "花卉", "贴花", "flower", "floral", "花瓣"},
		{"贴片", "布贴", "辅料", "鞋花", "装饰贴", "applique", "appliqué", "patch", "motif"},
	}
	hit := func(s string, words []string) bool {
		for _, k := range words {
			if strings.Contains(s, k) {
				return true
			}
		}
		return false
	}
	n := 0
	matches := 0
	for _, words := range groups {
		if hit(q, words) {
			n++
			if hit(body, words) {
				matches++
			}
		}
	}
	if n >= 2 {
		// A floral transfer without the requested stone material is an unrelated lead.
		return matches >= 2 && (!hit(q, groups[0]) || hit(body, groups[0])) && (!hit(q, groups[1]) || hit(body, groups[1])) && !hit(body, []string{"鞋带扣", "洞洞鞋", "clog", "shoelace", "背景图", "壁纸"})
	}
	return relevant(query, it)
}

func marketSources(q Request, term string) []source {
	var out []source
	if q.Mode != "products" || !strings.ContainsFunc(q.Query, func(r rune) bool { return r >= 0x4e00 && r <= 0x9fff }) {
		return nil
	}
	for _, spec := range []struct{ host, name string }{{"1688.com", "1688"}, {"taobao.com", "taobao"}, {"tmall.com", "tmall"}} {
		if q.Site != "" && !accepts(q.Site, spec.host) {
			continue
		}
		text := term
		if q.Site == "" {
			text += " site:" + spec.host
		}
		out = append(out, source{spec.name, "https://www.bing.com/search?format=rss&q=" + url.QueryEscape(text)})
	}
	return out
}
