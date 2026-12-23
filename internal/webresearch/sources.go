package webresearch

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"golang.org/x/net/html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var slugRE = regexp.MustCompile(`^[a-zA-Z0-9]+([ -]+[a-zA-Z0-9]+)*$`)
var separators = regexp.MustCompile(`[ -]+`)

func sources(q Request) []source {
	var out []source
	for _, raw := range q.URLs {
		out = append(out, source{"page", raw})
	}
	if q.Query == "" {
		return out
	}
	term := q.Query
	if q.Site != "" {
		term += " site:" + q.Site
	}
	if q.Language != "" {
		term += " language:" + q.Language
	}
	if q.Region != "" {
		term += " loc:" + q.Region
	}
	switch q.Mode {
	case "papers":
		out = append(out, source{"crossref", "https://api.crossref.org/works?rows=20&query.bibliographic=" + url.QueryEscape(q.Query)})
		term += " paper DOI"
	case "patents":
		term += " 专利"
		if q.Site == "" {
			out = append(out, source{"bing", "https://www.bing.com/search?format=rss&q=" + url.QueryEscape(term+" site:patents.google.com")}, source{"so", "https://www.so.com/s?q=" + url.QueryEscape(term+" site:xjishu.com")})
			return out
		}
	case "policy":
		if q.Site == "" {
			term += " site:gov.cn"
		}
	case "docs":
		term += " documentation reference"
	case "business":
		term += " 公司 行业 年报"
	case "media":
		term += " video OR audio"
	case "news":
		return append(out, source{"news", "https://www.bing.com/news/search?format=rss&q=" + url.QueryEscape(term)}, source{"so_news", "https://news.so.com/ns?q=" + url.QueryEscape(term)})
	case "images":
		return append(out, source{"images", "https://www.bing.com/images/search?q=" + url.QueryEscape(term)})
	case "products":
		if slugRE.MatchString(q.Query) && accepts("www.alibaba.com", q.Site) {
			out = append(out, source{"alibaba", "https://www.alibaba.com/wholesale/" + separators.ReplaceAllString(strings.ToLower(q.Query), "-") + ".html"})
		}
		out = append(out, marketSources(q, term)...)
		if slugRE.MatchString(q.Query) {
			term += " price"
		}
	}
	return append(out, source{"bing", "https://www.bing.com/search?format=rss&q=" + url.QueryEscape(term)}, source{"so", "https://www.so.com/s?q=" + url.QueryEscape(term)})
}

var wallTitle = regexp.MustCompile(`(?i)<title[^>]*>\s*(?:just a moment|访问异常页面|安全验证|访问验证|验证码|访问受限|滑动验证|人机验证|security check|verify you are human|captcha(?:\s*</title>))`)
var loginTitle = regexp.MustCompile(`(?i)<title[^>]*>\s*(?:请登录|用户登录|淘宝网?登录|登录淘宝|sign in to |请先登录|(?:登录|登入|sign in|log ?in)(?:\s*(?:</title>|[-|–—·]))|login required|authentication required)`)

func blocked(raw string, body []byte) string {
	u, _ := url.Parse(raw)
	if bytes.Contains(body, []byte(`id="main-frame-error"`)) || bytes.Contains(body, []byte(`class="neterror`)) || bytes.Contains(body, []byte("chrome-error://chromewebdata/")) || bytes.Contains(body, []byte("ERR_BLOCKED_BY_CLIENT")) && (bytes.Contains(body, []byte("已被屏蔽")) || bytes.Contains(body, []byte("blocked by"))) {
		return "browser_error_page"
	}
	if wallTitle.Match(body) || bytes.Contains(body, []byte("请输入验证码以便正常访问")) {
		return "verification_required"
	}
	if loginTitle.Match(body) || contains([]string{"login.1688.com", "login.taobao.com", "login.tmall.com", "passport.jd.com"}, strings.ToLower(u.Hostname())) {
		return "product_login_required"
	}
	if u.Hostname() == "login.alibaba.com" || bytes.Contains(body, []byte(`id="a-link"`)) && bytes.Contains(body, []byte("//login.alibaba.com/")) {
		return "product_login_required"
	}
	if u.Path == "/help/maintenance.html" {
		return "product_page_unavailable"
	}
	if bytes.Contains(body, []byte("<title>Just a moment...")) || bytes.Contains(body, []byte(`id="captcha-form"`)) {
		return "verification_required"
	}
	return ""
}
func (e Engine) fetch(ctx context.Context, q Request, s source) batch {
	b := batch{status: Outcome{Source: s.name}}
	if s.name != "page" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(q.SourceTimeout)*time.Second)
		defer cancel()
	}
	seen := map[string]bool{}
	next := s.link
	for n := 0; n < q.Pages && next != ""; n++ {
		if seen[next] {
			b.status.Error = "page_cycle"
			break
		}
		seen[next] = true
		p, hit, code := e.get(ctx, next, q.Refresh)
		b.status.Cached = hit
		if code != "" {
			b.status.Error = code
			break
		}
		next = ""
		var list []Item
		switch s.name {
		case "bing", "news", "1688", "taobao", "tmall":
			list = rss(p.body)
		case "crossref":
			list = papers(p.body)
		default:
			if strings.HasPrefix(p.kind, "image/") && q.Mode == "images" {
				list = []Item{{Title: "图片", URL: p.final, Image: p.final}}
				break
			}
			root, err := html.Parse(bytes.NewReader(p.body))
			if err != nil {
				b.status.Error = "parse_failed"
				break
			}
			switch s.name {
			case "images", "so", "brave", "so_news":
				list = index(root, s.name)
			case "alibaba":
				list = products(root, p.final)
			default:
				item := excerpt(root, p.final)
				if q.Render == "browser" || q.Render == "auto" && len([]rune(item.Summary)) < 80 {
					rendered, err := render(ctx, p, q, e)
					if err != nil {
						b.status.Error = err.Error()
						if q.Render == "browser" || contains([]string{"product_login_required", "verification_required", "browser_error_page", "product_page_unavailable"}, err.Error()) {
							break
						}
					} else {
						root = rendered
						item = excerpt(root, p.final)
						item.Rendered = true
					}
				}
				if q.Mode == "images" {
					list = pictures(root, p.final)
				}
				if q.Mode == "products" {
					list = products(root, p.final)
					if len(list) == 0 {
						list = domestic(root, p.final)
					}
				}
				if platform, _, _ := market(p.final); q.Mode == "products" && platform != "" && len(list) == 0 {
					b.status.Error = "product_fields_unavailable"
					break
				}
				if len(list) == 0 && item.Summary != "" && q.Mode != "images" {
					list = []Item{item}
				}
				if item.Rendered {
					for i := range list {
						list[i].Rendered = true
					}
				}
				if n+1 < q.Pages {
					next = nextPage(root, p.final)
				}
			}
		}
		for _, it := range list {
			if s.name == "so_news" && !relevant(q.Query, it) {
				continue
			}
			if (q.Mode == "products" || q.Mode == "images") && s.name != "page" && !matchesTopic(q.Query, it) {
				keep := false
				if s.name == "detail" {
					for _, term := range q.Queries {
						if matchesTopic(term, it) {
							keep = true
							break
						}
					}
				}
				if !keep {
					continue
				}
			}
			if it.Title == "" || !valid(it.URL) {
				continue
			}
			if q.Mode == "products" {
				platform, id, link := market(it.URL)
				if contains([]string{"1688", "taobao", "tmall"}, s.name) && s.name != platform {
					continue
				}
				if platform != "" {
					if it.SKU == "" {
						it.SKU = id
					}
					if q.Site == "" {
						it.URL = link
					}
				}
				if !it.Read {
					it.Evidence = "lead"
				}
			}
			if s.name == "bing" || s.name == "so" || s.name == "brave" || s.name == "news" {
				if (q.Mode != "products" && !relevant(q.Query, it)) || !specialized(q, it) {
					continue
				}
				if q.Mode == "images" && it.Image == "" {
					continue
				}
				if q.Mode == "products" {
					it.Summary = strings.TrimSpace(it.Summary)
				}
			}
			it.Sources = []string{s.name}
			b.items = append(b.items, it)
		}
	}
	b.status.Count = len(b.items)
	if len(b.items) == 0 && b.status.Error == "" {
		b.status.Error = "no_matching_content"
	}
	return b
}

// Some providers ignore site: or return ordinary web results for a vertical.
func specialized(q Request, it Item) bool {
	u, err := url.Parse(it.URL)
	if err != nil {
		return false
	}
	switch q.Mode {
	case "patents":
		if q.Site != "" {
			return accepts(u.Hostname(), q.Site)
		}
		for _, host := range []string{"patents.google.com", "cnipa.gov.cn", "patents.justia.com", "patentscope.wipo.int", "worldwide.espacenet.com", "xjishu.com", "patentimages.storage.googleapis.com", "patent9.com"} {
			if accepts(u.Hostname(), host) {
				return true
			}
		}
		return false
	case "policy":
		return q.Site != "" || accepts(u.Hostname(), "gov.cn")
	case "papers":
		t := strings.ToLower(it.Title + " " + it.Summary)
		return q.Site != "" || strings.Contains(t, "doi") || strings.Contains(t, "论文") || strings.Contains(t, "journal") || accepts(u.Hostname(), "arxiv.org") || accepts(u.Hostname(), "doi.org") || accepts(u.Hostname(), "cnki.net")
	}
	return true
}

func relevant(query string, it Item) bool {
	text := strings.ToLower(it.Title + " " + it.Summary)
	terms := strings.Fields(strings.ToLower(query))
	hits := 0
	for _, word := range terms {
		w := strings.Trim(word, "\"")
		if strings.Contains(text, w) {
			hits++
			continue
		}
		chars := []rune(w)
		if len(chars) >= 4 && chars[0] > 127 {
			pairs := 0
			for i := 1; i < len(chars); i++ {
				if strings.Contains(text, string(chars[i-1:i+1])) {
					pairs++
				}
			}
			if pairs*2 >= len(chars)-1 {
				hits++
			}
		}
	}
	return hits > 0 && hits*2 >= len(terms)
}
func attr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}
func walk(n *html.Node, visit func(*html.Node) bool) {
	if n == nil || !visit(n) {
		return
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		walk(child, visit)
	}
}
func text(n *html.Node) string {
	var b strings.Builder
	walk(n, func(x *html.Node) bool {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
			b.WriteByte(' ')
			return false
		}
		switch x.Data {
		case "script", "style", "noscript", "template", "head", "svg", "nav", "footer", "iframe":
			return false
		}
		return true
	})
	return strings.Join(strings.Fields(b.String()), " ")
}
func absolute(base, href string) string {
	if href == "" || strings.HasPrefix(href, "#") {
		return ""
	}
	u, _ := url.Parse(base)
	if u == nil {
		return ""
	}
	a, err := u.Parse(href)
	if err != nil {
		return ""
	}
	a.Fragment = ""
	if !valid(a.String()) {
		return ""
	}
	return a.String()
}
func nextPage(root *html.Node, base string) string {
	var link string
	u, _ := url.Parse(base)
	walk(root, func(n *html.Node) bool {
		if link != "" {
			return false
		}
		if (n.Data == "a" || n.Data == "link") && attr(n, "rel") == "next" {
			next := absolute(base, attr(n, "href"))
			v, _ := url.Parse(next)
			if next != base && v != nil && v.Host == u.Host && v.Scheme == u.Scheme {
				link = next
			}
		}
		return true
	})
	return link
}
func excerpt(root *html.Node, base string) Item {
	item := Item{URL: base, Read: true}
	main := root
	walk(root, func(n *html.Node) bool {
		switch n.Data {
		case "title":
			item.Title = clip(text(n), 190)
		case "article", "main":
			if main == root {
				main = n
			}
		case "meta":
			switch attr(n, "property") {
			case "og:image":
				item.Image = absolute(base, attr(n, "content"))
			case "article:published_time":
				item.Date = date(attr(n, "content"))
			}
		case "time":
			if item.Date == "" {
				item.Date = date(attr(n, "datetime"))
			}
		}
		return true
	})
	item.Summary = text(main)
	if item.Title == "" {
		item.Title = clip(item.Summary, 84)
	}
	return item
}
func date(raw string) string {
	if len(raw) >= 10 {
		if _, err := time.Parse(time.DateOnly, raw[:10]); err == nil {
			return raw[:10]
		}
	}
	for _, layout := range []string{time.RFC1123, time.RFC1123Z, time.RFC822} {
		if v, err := time.Parse(layout, raw); err == nil {
			return v.Format(time.DateOnly)
		}
	}
	return ""
}
func rss(data []byte) []Item {
	var feed struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			Summary string `xml:"description"`
			Date    string `xml:"pubDate"`
		} `xml:"channel>item"`
	}
	if xml.Unmarshal(data, &feed) != nil {
		return nil
	}
	var out []Item
	for _, x := range feed.Items {
		doc, _ := html.Parse(strings.NewReader(x.Summary))
		out = append(out, Item{Title: x.Title, URL: x.Link, Summary: text(doc), Date: date(x.Date)})
	}
	return out
}
func papers(data []byte) []Item {
	var doc struct {
		Message struct {
			Items []struct {
				Title     []string
				URL, DOI  string
				Published struct {
					Parts [][]int `json:"date-parts"`
				}
			}
		}
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	var out []Item
	for _, p := range doc.Message.Items {
		if len(p.Title) == 0 {
			continue
		}
		it := Item{URL: p.URL, Title: p.Title[0], Summary: "DOI " + p.DOI}
		if dates := p.Published.Parts; len(dates) > 0 && len(dates[0]) == 3 {
			d := dates[0]
			it.Date = date(fmt.Sprintf("%04d-%02d-%02d", d[0], d[1], d[2]))
		}
		out = append(out, it)
	}
	return out
}
func index(root *html.Node, kind string) []Item {
	var out []Item
	walk(root, func(n *html.Node) bool {
		if n.Data != "a" {
			return true
		}
		if kind == "so_news" {
			if n.Parent != nil && attr(n.Parent, "data-from") == "news" && attr(n, "href") == attr(n.Parent, "data-url") {
				item := Item{Title: attr(n, "title"), URL: attr(n, "href")}
				walk(n, func(el *html.Node) bool {
					if el.Data == "p" && strings.Contains(attr(el, "class"), "summary") {
						item.Summary = text(el)
					}
					if el.Data == "span" && strings.Contains(attr(el, "class"), "time") {
						item.Date = date(text(el))
					}
					return true
				})
				out = append(out, item)
			}
			return false
		}
		if kind == "images" {
			var img struct{ Murl, Purl, T string }
			if json.Unmarshal([]byte(attr(n, "m")), &img) == nil && valid(img.Murl) && valid(img.Purl) {
				if img.T == "" {
					img.T = "图片候选 " + strconv.Itoa(len(out)+1)
				}
				out = append(out, Item{Title: img.T, URL: img.Purl, Image: img.Murl})
			}
			return false
		}
		link := attr(n, "data-mdurl")
		if link == "" {
			link = attr(n, "href")
		}
		u, err := url.Parse(link)
		if err != nil || accepts(u.Hostname(), "so.com") || accepts(u.Hostname(), "brave.com") {
			return false
		}
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Data == "h2" || p.Data == "h3" || strings.Contains(attr(n, "class"), "result-header") {
				out = append(out, Item{Title: text(n), URL: link})
				break
			}
		}
		return false
	})
	return out
}
