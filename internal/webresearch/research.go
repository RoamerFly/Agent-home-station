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
	Queries         []string `json:"queries,omitempty"`
	Candidates      int      `json:"candidate_limit,omitempty"`
	ScanOffset      int      `json:"scan_offset,omitempty"`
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
	Size       string `json:"size_check,omitempty"`
	Evidence   string `json:"evidence,omitempty"`
	descriptor *signature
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
	Stats     Stats     `json:"stats"`
	NextScan  *int      `json:"next_scan_offset,omitempty"`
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
	Gallery        *Gallery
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
	return e.readResource(ctx, raw, refresh, false)
}
func (e Engine) readResource(ctx context.Context, raw string, refresh, picture bool) (page, bool, string) {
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
			meter(ctx).hits.Add(1)
			return entry.page, true, ""
		}
	}
	reader := e.Read
	if reader == nil {
		reader = mcptools.ReadPublicPluginPage
	}
	until, _ := ctx.Deadline()
	meter(ctx).reads.Add(1)
	if picture {
		meter(ctx).images.Add(1)
	}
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
	if q.Candidates < 0 || q.ScanOffset < 0 || (len(q.Queries) > 0 || q.Candidates > 0 || q.ScanOffset > 0) && q.Mode != "products" && q.Mode != "images" {
		return false
	}
	q.Queries = append([]string(nil), q.Queries...)
	for i, v := range q.Queries {
		if strings.TrimSpace(v) == "" {
			return false
		}
		q.Queries[i] = strings.TrimSpace(v)
	}
	if q.Query == "" && len(q.Queries) > 0 {
		q.Query = q.Queries[0]
		q.Queries = q.Queries[1:]
	}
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
		if q.Mode == "products" || q.Mode == "images" {
			q.Limit = 3
		}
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
	return q.Query != "" || len(q.URLs) > 0 || q.Mode == "products" || q.Mode == "images"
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
func (e Engine) run(parent context.Context, q Request) Result {
	r := Result{Mode: q.Mode, Untrusted: true, Notice: "候选和网页均为外部资料。不同域名不等于独立证据，图片相似度不能确认同款。"}
	if !q.defaults() || len(e.ReferenceBytes) > 0 && (q.Mode != "images" && q.Mode != "products" || q.Reference != "") {
		r.Error = "invalid_research_arguments"
		return r
	}
	r.Mode = q.Mode
	ctx, cancel := context.WithTimeout(parent, time.Duration(q.Timeout)*time.Second)
	defer cancel()
	r.Stats.Limit = q.Limit
	visual := q.Reference != "" || len(e.ReferenceBytes) > 0
	indexing := e.Gallery != nil && (q.Mode == "products" || q.Mode == "images") && (q.Query != "" || len(q.URLs) > 0)
	if !visual && !indexing && (q.Candidates > 0 || q.ScanOffset > 0 || (q.Query == "" && len(q.URLs) == 0)) {
		r.Error = "invalid_research_arguments"
		return r
	}
	if (visual || indexing) && q.Candidates == 0 {
		q.Candidates = max(32, q.Limit)
		if len(q.URLs) == 0 && q.Query == "" {
			q.Candidates = max(256, q.Limit)
		}
	}
	if visual || indexing {
		r.Stats.Scan = q.Candidates
	}
	tasks := sources(q)
	terms := []string{q.Query}
	assigned := map[string]string{}
	for _, s := range tasks {
		assigned[s.link] = q.Query
	}
	for _, term := range q.Queries {
		if contains(terms, term) {
			continue
		}
		terms = append(terms, term)
		sub := q
		sub.Query = term
		sub.URLs = nil
		for _, s := range sources(sub) {
			if _, ok := assigned[s.link]; ok {
				continue
			}
			assigned[s.link] = term
			tasks = append(tasks, s)
		}
	}
	var all []Item
	restricted := make(map[string]bool)
	collect := func(tasks []source) {
		out := make([]batch, len(tasks))
		parallel(ctx, len(tasks), func(i int) {
			local := q
			if term, ok := assigned[tasks[i].link]; ok {
				local.Query = term
			}
			out[i] = e.fetch(ctx, local, tasks[i])
		})
		for i, b := range out {
			if b.status.Source == "" {
				b.status = Outcome{Source: tasks[i].name, Error: "cancelled_or_timeout"}
			}
			if requiresManualAccess(b.status.Error) {
				restricted[tasks[i].link] = true
			}
			r.Sources = append(r.Sources, b.status)
			if b.status.Error != "" {
				r.Partial = true
			}
			all = append(all, b.items...)
		}
	}
	fromIndex := len(tasks) == 0
	if fromIndex {
		all = e.lookup(q)
		if len(all) == 0 {
			r.Error = "image_index_empty"
			return r
		}
		r.Sources = append(r.Sources, Outcome{Source: "local_gallery", Count: len(all)})
	} else {
		collect(tasks)
	}
	all = rank(q, all)
	if len(all) == 0 && q.Mode == "products" && ctx.Err() == nil {
		// A long English catalogue slug can be empty even when broader
		// categories have listings. Keep the original relevance filter.
		var retry []source
		for i, s := range tasks {
			if s.name != "alibaba" || r.Sources[i].Error != "no_matching_content" {
				continue
			}
			original := assigned[s.link]
			words := separators.Split(original, -1)
			if len(words) < 4 {
				continue
			}
			for _, parts := range [][]string{words[1 : len(words)-1], words[len(words)-3:]} {
				sub := q
				sub.Query = strings.Join(parts, " ")
				sub.URLs = nil
				for _, category := range sources(sub) {
					if _, exists := assigned[category.link]; exists || category.name != "alibaba" {
						continue
					}
					assigned[category.link] = original
					retry = append(retry, category)
				}
			}
			if len(retry) > 0 {
				break
			}
		}
		if len(retry) > 0 {
			collect(retry)
			all = rank(q, all)
		}
	}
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
		} else {
			for _, it := range all {
				if p, _, _ := market(it.URL); p != "" && p != "alibaba" && !it.Read {
					detail = 2
					break
				}
			}
		}
	}
	if detail > 0 && !fromIndex {
		var pages []source
		for _, it := range all {
			if !it.Read && it.Price == "" && len(pages) < detail && !restricted[it.URL] {
				if q.Mode == "products" && q.Detail == nil {
					if p, _, _ := market(it.URL); p == "alibaba" {
						continue
					}
				}
				pages = append(pages, source{"detail", it.URL})
			}
		}
		collect(pages)
		all = rank(q, all)
	}
	if q.Mode == "products" {
		intent := strings.Join(terms, " ")
		r.Notice = "候选未确认同款。相似度并非置信度，目录价和缓存需核实。"
		for i := range all {
			all[i].Size = dimensionCheck(intent, all[i].Title+" "+all[i].Specs)
		}
		// A verified detail supersedes its unpriced index lead.
		verified := map[string]bool{}
		for _, it := range all {
			if it.Read && it.Price != "" {
				verified[it.URL] = true
			}
		}
		filtered := all[:0]
		for _, it := range all {
			if it.Evidence != "lead" || !verified[it.URL] {
				filtered = append(filtered, it)
			}
		}
		all = filtered
		orderPrices(all)
		sort.SliceStable(all, func(i, j int) bool {
			if !fitsIntent(intent, all[i]) || !fitsIntent(intent, all[j]) {
				return fitsIntent(intent, all[i]) && !fitsIntent(intent, all[j])
			}
			return all[i].Size == "listed_size" && all[j].Size != "listed_size"
		})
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
	r.Total = len(all)
	if (visual || indexing) && len(all) > 0 {
		if q.ScanOffset >= len(all) {
			r.Error = "offset_outside_results"
			return r
		}
		end := q.ScanOffset + min(q.Candidates, len(all)-q.ScanOffset)
		if end < len(all) {
			r.NextScan = &end
		}
		all = all[q.ScanOffset:end]
		if code := e.compare(ctx, q, all, &r); code != "" {
			r.Error = code
			return r
		}
	}
	if q.Offset > len(all) {
		r.Error = "offset_outside_results"
		return r
	}
	if parent.Err() != nil {
		r.Error = "request_cancelled"
		return r
	}
	if len(all) == 0 {
		// Keep a precise reason even in the agent path, where callers may only see the error code.
		if len(r.Sources) > 0 && (len(r.Sources) == 1 || len(r.Sources) == 2 && r.Sources[1].Source == "product_quotes") && r.Sources[0].Error != "" {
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
		if q.Mode == "products" {
			it.Title = clip(it.Title, 88)
			if it.Evidence == "" {
				if it.Price != "" {
					it.Evidence = "catalog_quote"
				} else {
					it.Evidence = "lead"
				}
			}
		} else {
			it.Title = clip(it.Title, 200)
		}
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
		if q.Mode == "products" && it.Evidence == "lead" {
			if marketName, sku, _ := market(it.URL); marketName != "" {
				key = marketName + "#" + sku
			}
		} else if q.Mode == "products" {
			key += "\x00" + strings.Join([]string{it.SKU, it.Currency, it.Price, it.Seller, it.Unit, it.Title, it.Specs}, "\x00")
		}
		it.score = 0
		text := strings.ToLower(it.Title + " " + it.Summary)
		for _, query := range append([]string{q.Query}, q.Queries...) {
			score := 0
			for _, term := range strings.Fields(strings.ToLower(query)) {
				if strings.Contains(text, term) {
					score += 3
				}
			}
			it.score = max(it.score, score)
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

func requiresManualAccess(code string) bool {
	return code == "product_login_required" || code == "verification_required" || code == "http_401"
}

// A blocked search index should not prompt for sign-in when other public
// sources work. Preserve the reason for explicit links even in a mixed batch.
func (r *Result) explainAccess() {
	code := r.Error
	if !requiresManualAccess(code) {
		for _, s := range r.Sources {
			if (s.Source == "page" || s.Source == "detail") && requiresManualAccess(s.Error) {
				code = s.Error
				break
			}
		}
	}
	if !requiresManualAccess(code) {
		return
	}
	if r.Error == "public_sources_incomplete" {
		r.Error = code
	}
	if requiresManualAccess(r.Error) {
		r.Notice = mcptools.FailureDescription(&mcptools.WebError{Code: code})
	} else if r.Partial {
		r.Notice += "部分页面需要登录或人工验证，请在自己的浏览器中打开原链接操作。"
	}
}
