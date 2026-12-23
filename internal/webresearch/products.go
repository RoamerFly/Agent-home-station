package webresearch

import (
	"encoding/json"
	"golang.org/x/net/html"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func pictures(root *html.Node, base string) []Item {
	var out []Item
	walk(root, func(n *html.Node) bool {
		if n.Data == "img" {
			raw := attr(n, "data-src")
			if raw == "" {
				raw = attr(n, "src")
			}
			if src := absolute(base, raw); src != "" {
				title := attr(n, "alt")
				if title == "" {
					title = "图片候选"
				}
				out = append(out, Item{Title: title, URL: base, Image: src})
			}
		}
		return true
	})
	return out
}
func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case map[string]any:
		if n, ok := x["name"].(string); ok {
			return n
		}
		if u, ok := x["url"].(string); ok {
			return u
		}
	case []any:
		if len(x) > 0 {
			return scalar(x[0])
		}
	}
	return ""
}

var inlineMarkup = regexp.MustCompile(`(?i)</?(?:strong|em|b)>`)
var priceLine = regexp.MustCompile(`^\s*\$([0-9]+(?:\.[0-9]+)?)(?:\s*-\s*\$?([0-9.]+))?[^$A-Za-z]{0,4}(?:\$[0-9.]+ [0-9]+% off )?MOQ:\s*([0-9,.]+ [a-zA-Z]+)(?: [0-9,]+ sold)? (.{1,95}?) [0-9]+ CN\b`)

func products(root *html.Node, base string) []Item {
	var out []Item
	host, _ := url.Parse(base)
	var body string
	if accepts(host.Hostname(), "alibaba.com") {
		body = text(root)
	}
	var parse func(any)
	parse = func(v any) {
		switch p := v.(type) {
		case []any:
			for _, entry := range p {
				parse(entry)
			}
		case map[string]any:
			if p["@type"] != "Product" {
				for _, key := range []string{"@graph", "itemListElement", "item", "mainEntity"} {
					parse(p[key])
				}
				return
			}
			item := Item{Read: true, Title: inlineMarkup.ReplaceAllString(scalar(p["name"]), ""), URL: absolute(base, scalar(p["url"])), Image: absolute(base, scalar(p["image"])), SKU: scalar(p["sku"]), Summary: scalar(p["description"])}
			if item.URL == "" {
				item.URL = base
			}
			if body != "" {
				u, _ := url.Parse(item.URL)
				if !accepts(u.Hostname(), "alibaba.com") {
					return
				}
				if id := strings.LastIndex(u.Path, "_"); id >= 0 {
					item.SKU = strings.TrimSuffix(u.Path[id+1:], ".html")
				}
				u.RawQuery = ""
				item.URL = u.String()
				if i := strings.Index(body, item.Title); item.Title != "" && i >= 0 {
					line := body[i+len(item.Title):]
					if match := priceLine.FindStringSubmatch(line[:min(len(line), 360)]); match != nil {
						item.Price = match[1]
						if match[2] != "" {
							item.Price += "-" + match[2]
						}
						item.Currency = "USD"
						item.Unit = "MOQ " + match[3]
						item.Seller = match[4]
					}
				}
			}
			for _, k := range []string{"size", "color", "material", "model", "brand"} {
				if value := scalar(p[k]); value != "" {
					item.Specs += k + "=" + value + " "
				}
			}
			offers, ok := p["offers"].([]any)
			if !ok {
				offers = []any{p["offers"]}
			}
			if len(offers) == 0 {
				offers = []any{nil}
			}
			for _, v := range offers {
				o, _ := v.(map[string]any)
				it := item
				if value := scalar(o["price"]); value != "" {
					it.Price = value
					it.Currency = scalar(o["priceCurrency"])
				} else if low := scalar(o["lowPrice"]); low != "" {
					it.Price = low
					if hi := scalar(o["highPrice"]); hi != "" {
						if a, b := priceValue(low), priceValue(hi); a > b {
							it.Price = hi + "-" + low
						} else if hi != low {
							it.Price += "-" + hi
						}
					}
					it.Currency = scalar(o["priceCurrency"])
				}
				if value := scalar(o["sku"]); value != "" {
					it.SKU = value
				}
				if value := scalar(o["seller"]); value != "" {
					it.Seller = value
				}
				it.Stock = scalar(o["availability"])
				if v := scalar(o["eligibleQuantity"]); v != "" {
					it.Unit = v
				}
				out = append(out, it)
			}
		}
	}
	walk(root, func(n *html.Node) bool {
		if n.Data == "script" && strings.EqualFold(attr(n, "type"), "application/ld+json") && n.FirstChild != nil {
			var doc any
			if json.Unmarshal([]byte(n.FirstChild.Data), &doc) == nil {
				parse(doc)
			}
		}
		return true
	})
	return out
}
func priceValue(raw string) float64 {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || v < 0 {
		return math.Inf(1)
	}
	return v
}
func orderPrices(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Similarity != nil || b.Similarity != nil {
			if a.Similarity == nil {
				return false
			}
			if b.Similarity == nil {
				return true
			}
			if *a.Similarity != *b.Similarity {
				return *a.Similarity > *b.Similarity
			}
		}
		if (a.Price != "") != (b.Price != "") {
			return a.Price != ""
		}
		if a.score != b.score {
			return a.score > b.score
		}
		if a.Currency != b.Currency {
			return b.Currency == "" || a.Currency != "" && a.Currency < b.Currency
		}
		if a.Currency == "" {
			return false
		}
		if a.Unit != b.Unit {
			return a.Unit < b.Unit
		}
		l, _, _ := strings.Cut(a.Price, "-")
		r, _, _ := strings.Cut(b.Price, "-")
		return priceValue(l) < priceValue(r)
	})
}
