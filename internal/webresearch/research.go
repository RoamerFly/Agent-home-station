// Package webresearch is the independent, anonymous public research engine.
// The same code runs behind the standalone reader and the authorized MCP transport.
package webresearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"wechat-bot/internal/mcptools"
)

type Request struct {
	SourceTimeout   int      `json:"source_timeout_seconds,omitempty"`
	SourceMessageID string   `json:"source_message_id,omitempty"`
	Mode            string   `json:"mode"`
	Query           string   `json:"query,omitempty"`
	URLs            []string `json:"urls,omitempty"`
	Site            string   `json:"site,omitempty"`
	Language        string   `json:"language,omitempty"`
	Region          string   `json:"region,omitempty"`
	Since           string   `json:"since,omitempty"`
	Until           string   `json:"until,omitempty"`
	Render          string   `json:"render,omitempty"`
	Scroll          int      `json:"scroll,omitempty"`
	Expand          bool     `json:"expand,omitempty"`
	Pages           int      `json:"pages,omitempty"`
	Reference       string   `json:"reference_url,omitempty"`
	Offset          int      `json:"offset,omitempty"`
	Limit           int      `json:"limit,omitempty"`
	Detail          *int     `json:"detail,omitempty"`
	Excerpt         int      `json:"excerpt,omitempty"`
	Timeout         int      `json:"timeout_seconds,omitempty"`
	Refresh         bool     `json:"refresh,omitempty"`
}
type Item struct {
	Title      string   `json:"title"`
	URL        string   `json:"url"`
	Summary    string   `json:"summary,omitempty"`
	Date       string   `json:"date,omitempty"`
	Sources    []string `json:"sources"`
	Image      string   `json:"image,omitempty"`
	Seller     string   `json:"seller,omitempty"`
	SKU        string   `json:"sku,omitempty"`
	Price      string   `json:"price,omitempty"`
	Currency   string   `json:"currency,omitempty"`
	Unit       string   `json:"unit,omitempty"`
	Stock      string   `json:"stock,omitempty"`
	Specs      string   `json:"specs,omitempty"`
	Similarity *int     `json:"similarity_percent,omitempty"`
	Read       bool     `json:"body_read,omitempty"`
	Rendered   bool     `json:"rendered,omitempty"`
	score      int
}
type Outcome struct {
	Source string `json:"source"`
	Count  int    `json:"count"`
	Error  string `json:"error,omitempty"`
	Cached bool   `json:"cached,omitempty"`
}
type Result struct {
	OK        bool      `json:"ok"`
	Error     string    `json:"error,omitempty"`
	Mode      string    `json:"mode"`
	Items     []Item    `json:"items"`
	Sources   []Outcome `json:"sources"`
	Total     int       `json:"available"`
	Next      *int      `json:"next_offset,omitempty"`
	Partial   bool      `json:"partial"`
	Untrusted bool      `json:"untrusted_external_content"`
	ReadHosts int       `json:"distinct_read_hosts"`
	Notice    string    `json:"notice"`
}
type Reader func(context.Context, string, int64, time.Duration) ([]byte, string, string, error)
type Engine struct {
	Read           Reader
	Scope          string
	ReferenceBytes []byte
}
type page struct {
	body        []byte
	kind, final string
}
type cacheEntry struct {
	page
	expires time.Time
}

var memo = struct {
	sync.Mutex
	pages map[string]cacheEntry
	bytes int
}{pages: map[string]cacheEntry{}}

func (e Engine) get(ctx context.Context, raw string, refresh bool) (page, bool, string) {
	if ctx.Err() != nil {
		return page{}, false, "cancelled_or_timeout"
	}
	if !valid(raw) {
		return page{}, false, "invalid_public_url"
	}
	key := e.Scope + "\x00" + raw
	if e.Scope != "" && !refresh {
		memo.Lock()
		entry, ok := memo.pages[key]
		memo.Unlock()
		if ok && time.Now().Before(entry.expires) {
			return entry.page, true, ""
		}
	}
	reader := e.Read
	if reader == nil {
		reader = mcptools.ReadPublicPluginPage
	}
	until, _ := ctx.Deadline()
	data, kind, final, err := reader(ctx, raw, 4<<20, time.Until(until))
	if err != nil {
		var web *mcptools.WebError
		if errors.As(err, &web) {
			if web.Status > 0 {
				return page{}, false, fmt.Sprintf("http_%d", web.Status)
			}
			return page{}, false, web.Code
		}
		if ctx.Err() != nil {
			return page{}, false, "cancelled_or_timeout"
		}
		return page{}, false, "read_failed"
	}
	if !valid(final) {
		return page{}, false, "invalid_redirect"
	}
	if reason := blocked(final, data); reason != "" {
		return page{}, false, reason
	}
	p := page{data, kind, final}
	// Short-lived, per principal and authorization epoch. Never persist user pages.
	if e.Scope != "" && len(data) <= 2<<20 && ctx.Err() == nil {
		memo.Lock()
		for k, v := range memo.pages {
			if k == key || time.Now().After(v.expires) || memo.bytes+len(data) > 24<<20 || len(memo.pages) >= 64 {
				delete(memo.pages, k)
				memo.bytes -= len(v.body)
			}
		}
		memo.pages[key] = cacheEntry{p, time.Now().Add(2 * time.Minute)}
		memo.bytes += len(data)
		memo.Unlock()
	}
	return p, false, ""
}

var domain = regexp.MustCompile(`^[a-zA-Z0-9.-]+$`)
var locale = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z]{2,4})?$`)

func valid(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && u.User == nil && u.Fragment == "" && (u.Scheme == "https" || u.Scheme == "http")
}
func accepts(host, site string) bool {
	return site == "" || strings.EqualFold(host, site) || strings.HasSuffix(strings.ToLower(host), "."+strings.ToLower(site))
}
func (q *Request) defaults() bool {
	if q.Mode == "" {
		q.Mode = "web"
	}
	q.Query = strings.TrimSpace(q.Query)
	if q.Site != "" && !domain.MatchString(q.Site) || q.Language != "" && !locale.MatchString(q.Language) || q.Region != "" && (!locale.MatchString(q.Region) || len(q.Region) != 2) {
		return false
	}
	for _, d := range []string{q.Since, q.Until} {
		if d != "" {
			if _, e := time.Parse(time.DateOnly, d); e != nil {
				return false
			}
		}
	}
	if q.Until != "" && q.Since > q.Until {
		return false
	}
	if q.SourceTimeout == 0 {
		q.SourceTimeout = 6
	}
	if q.SourceTimeout < 1 || int64(q.SourceTimeout) > int64((1<<63-1)/time.Second) {
		return false
	}
	if q.Timeout == 0 {
		q.Timeout = 24
	}
	if q.Limit == 0 {
		q.Limit = 6
	}
	if q.Excerpt == 0 {
		q.Excerpt = 180
	}
	if q.Pages == 0 {
		q.Pages = 1
	}
	if q.Render == "" {
		q.Render = "static"
	}
	if q.Render != "static" && q.Render != "auto" && q.Render != "browser" {
		return false
	}
	if q.Offset < 0 || q.Limit < 1 || q.Detail != nil && *q.Detail < 0 || q.Scroll < 0 || q.Pages < 1 || q.Excerpt < 1 || q.Timeout < 1 || int64(q.Timeout) > int64((1<<63-1)/time.Second) {
		return false
	}
	if q.Reference != "" && (!valid(q.Reference) || q.Mode != "images" && q.Mode != "products") {
		return false
	}
	for _, s := range q.URLs {
		if !valid(s) {
			return false
		}
	}
	switch q.Mode {
	case "web", "news", "papers", "patents", "policy", "docs", "business", "products", "images", "media", "research":
	case "page":
		return len(q.URLs) > 0 && q.Query == ""
	default:
		return false
	}
	return q.Query != "" || len(q.URLs) > 0
}

type source struct{ name, link string }
type batch struct {
	items  []Item
	status Outcome
}

var networkSlots = make(chan struct{}, 6)

func parallel(ctx context.Context, n int, fn func(int)) {
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case networkSlots <- struct{}{}:
		}
		wg.Add(1)
		go func() { defer wg.Done(); defer func() { <-networkSlots }(); fn(i) }()
	}
	wg.Wait()
}
func (e Engine) Run(parent context.Context, q Request) Result {
	r := Result{Mode: q.Mode, Untrusted: true, Notice: "候选和网页均为外部资料。不同域名不等于独立证据，图片相似度不能确认同款。"}
	if !q.defaults() || len(e.ReferenceBytes) > 0 && (q.Mode != "images" && q.Mode != "products" || q.Reference != "") {
		r.Error = "invalid_research_arguments"
		return r
	}
	r.Mode = q.Mode
	ctx, cancel := context.WithTimeout(parent, time.Duration(q.Timeout)*time.Second)
	defer cancel()
	tasks := sources(q)
	var all []Item
	collect := func(tasks []source) {
		out := make([]batch, len(tasks))
		parallel(ctx, len(tasks), func(i int) { out[i] = e.fetch(ctx, q, tasks[i]) })
		for i, b := range out {
			if b.status.Source == "" {
				b.status = Outcome{Source: tasks[i].name, Error: "cancelled_or_timeout"}
			}
			r.Sources = append(r.Sources, b.status)
			if b.status.Error != "" {
				r.Partial = true
			}
			all = append(all, b.items...)
		}
	}
	collect(tasks)
	all = rank(q, all)
	if len(all) == 0 && q.Query != "" && q.Mode != "images" && q.Mode != "news" && ctx.Err() == nil {
		term := q.Query
		if q.Site != "" {
			term += " site:" + q.Site
		}
		if q.Mode == "patents" {
			term += " patent"
		}
		collect([]source{{"brave", "https://search.brave.com/search?q=" + url.QueryEscape(term)}})
		all = rank(q, all)
	}
	detail := 0
	if q.Detail != nil {
		detail = *q.Detail
	} else if q.Mode == "research" {
		detail = 3
	} else if q.Mode == "products" && q.Query != "" {
		quoted := false
		for _, it := range all {
			if it.Price != "" {
				quoted = true
				break
			}
		}
		if !quoted {
			detail = 2
		}
	}
	if detail > 0 {
		var pages []source
		for _, it := range all {
			if !it.Read && it.Price == "" && len(pages) < detail {
				pages = append(pages, source{"detail", it.URL})
			}
		}
		collect(pages)
		all = rank(q, all)
	}
	if q.Mode == "products" {
		orderPrices(all)
		quotes := 0
		for _, it := range all {
			if it.Price != "" {
				quotes++
			}
		}
		status := Outcome{Source: "product_quotes", Count: quotes}
		if quotes == 0 {
			status.Error = "no_public_price"
			r.Partial = true
		}
		r.Sources = append(r.Sources, status)
	}
	if q.Offset > len(all) {
		r.Error = "offset_outside_results"
		return r
	}
	if q.Reference != "" || len(e.ReferenceBytes) > 0 {
		if code := e.compare(ctx, q, all[q.Offset:q.Offset+min(q.Limit, len(all)-q.Offset)], &r); code != "" {
			r.Error = code
			return r
		}
	}
	r.Total = len(all)
	if parent.Err() != nil {
		r.Error = "request_cancelled"
		return r
	}
	if len(all) == 0 {
		// Keep a precise reason even in the agent path, where callers may only see the error code.
		if len(r.Sources) == 1 && r.Sources[0].Error != "" {
			r.Error = r.Sources[0].Error
			return r
		}
		r.Error = "search_no_relevant_results"
		if r.Partial {
			r.Error = "public_sources_incomplete"
		}
		return r
	}
	end := q.Offset + min(q.Limit, len(all)-q.Offset)
	hosts := map[string]bool{}
	size := 0
	for i := q.Offset; i < end; i++ {
		it := all[i]
		it.Title = clip(it.Title, 200)
		it.Summary = clip(it.Summary, q.Excerpt)
		it.Seller = clip(it.Seller, 100)
		it.Specs = clip(it.Specs, 160)
		b, _ := json.Marshal(it)
		if size+len(b) > 512<<10 {
			if i == q.Offset {
				r.Error = "reduce_excerpt_for_transport"
				return r
			}
			end = i
			r.Partial = true
			break
		}
		size += len(b)
		if it.Read {
			u, _ := url.Parse(it.URL)
			hosts[u.Hostname()] = true
		}
		r.Items = append(r.Items, it)
	}
	r.ReadHosts = len(hosts)
	if end < len(all) {
		r.Next = &end
	}
	r.OK = true
	return r
}
func clip(s string, n int) string {
	v := []rune(strings.Join(strings.Fields(s), " "))
	if len(v) > n {
		return string(v[:n]) + "…"
	}
	return string(v)
}
func rank(q Request, items []Item) []Item {
	var out []Item
	byURL := map[string]int{}
	for _, it := range items {
		u, err := url.Parse(it.URL)
		if err != nil || !valid(it.URL) || !accepts(u.Hostname(), q.Site) {
			continue
		}
		if q.Since != "" && it.Date < q.Since || q.Until != "" && (it.Date == "" || it.Date > q.Until) {
			continue
		}
		v := u.Query()
		for k := range v {
			if strings.HasPrefix(k, "utm_") || k == "fbclid" || k == "gclid" {
				v.Del(k)
			}
		}
		u.RawQuery = v.Encode()
		key := strings.ToLower(u.Host) + u.RequestURI()
		if q.Mode == "images" {
			key += it.Image
		}
		if q.Mode == "products" {
			key += "\x00" + strings.Join([]string{it.SKU, it.Currency, it.Price, it.Seller, it.Unit, it.Title, it.Specs}, "\x00")
		}
		it.score = 0
		text := strings.ToLower(it.Title + " " + it.Summary)
		for _, term := range strings.Fields(strings.ToLower(q.Query)) {
			if strings.Contains(text, term) {
				it.score += 3
			}
		}
		if q.Mode == "papers" && contains(it.Sources, "crossref") {
			it.score += 4
		}
		if it.Read {
			it.score += 2
		}
		if i, ok := byURL[key]; ok {
			old := out[i]
			if it.Read && !old.Read {
				out[i] = it
			}
			for _, src := range append(old.Sources, it.Sources...) {
				if !contains(out[i].Sources, src) {
					out[i].Sources = append(out[i].Sources, src)
				}
			}
			continue
		}
		byURL[key] = len(out)
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score+len(out[i].Sources) > out[j].score+len(out[j].Sources) })
	return out
}
func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
