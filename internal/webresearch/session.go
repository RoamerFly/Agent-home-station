package webresearch

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// This path is available to the owner at a local console only. It is not a
// research parameter, an MCP capability or a connection to a personal profile.
func sessionEntry(input string) (start, platform string) {
	switch input {
	case "1688":
		return "https://www.1688.com/", "1688"
	case "taobao":
		return "https://www.taobao.com/", "taobao"
	case "alibaba":
		return "https://www.alibaba.com/", "alibaba"
	case "lens":
		return "https://lens.google.com/", "lens"
	}
	p, _, link := market(input)
	if !strings.HasPrefix(input, "https://") {
		return "", ""
	}
	return link, p
}

func approvedProduct(raw, platform, start string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	u.Fragment = ""
	p, _, link := market(u.String())
	if p == "" || p != platform && platform != "lens" && !(platform == "taobao" && p == "tmall") {
		return ""
	}
	if _, _, original := market(start); original != "" && original != link {
		return ""
	}
	// No vanity hosts or intermediate redirects.
	canonical, _ := url.Parse(link)
	if u.Host != canonical.Host && u.Host != "m.1688.com" && u.Host != "item.m.taobao.com" && u.Host != "detail.m.tmall.com" && u.Host != "m.alibaba.com" {
		return ""
	}
	return link
}

func consoleAnswer(ctx context.Context, in *bufio.Reader, errOut io.Writer, prompt string) string {
	fmt.Fprintln(errOut, prompt)
	answer := make(chan string, 1)
	go func() { line, _ := in.ReadString('\n'); answer <- strings.TrimSpace(line) }()
	select {
	case line := <-answer:
		return line
	case <-ctx.Done():
		return ""
	}
}

// Only extract allowlisted, short product fields. Never read forms, page HTML,
// cookie stores, tokens, login state, general page text or unrelated tabs.
const productFields = `(()=> {
 const v=s=>document.querySelector(s)?.textContent?.trim().slice(0,120)||'';
 const m=s=>document.querySelector('meta[property="'+s+'"]')?.content?.slice(0,140)||'';
 if(document.querySelector('#main-frame-error,body.neterror,#captcha-form,input[type=password]') || /登录|验证|访问异常|sign in|captcha/i.test(document.title)) return null;
 return {url:location.href,title:m('og:title')||v('h1')||document.title.slice(0,120),
 amount:m('product:price:amount'),currency:m('product:price:currency'),
 displayed:v('[itemprop=price],.price-range,.price-text,#J_StrPrice,[class*=priceText],[class*=priceValue],.price-value,.price-main'),
 seller:v('.shop-name,.company-name,[class*=shopName],[itemprop=seller]')};
})()`

type sessionFields struct{ URL, Title, Amount, Currency, Displayed, Seller string }

func sessionItem(f sessionFields, link string) (Item, bool) {
	it := Item{URL: link, Title: clip(f.Title, 110), Seller: clip(f.Seller, 80), Evidence: "owner_view", Read: true, Rendered: true, Sources: []string{"owner_session"}}
	_, it.SKU, _ = market(link)
	if f.Title == "" || it.SKU == "" {
		return Item{}, false
	}
	if amount.MatchString(f.Amount) && contains([]string{"USD", "CNY", "EUR", "GBP", "HKD"}, f.Currency) {
		it.Price = f.Amount
		it.Currency = f.Currency
	} else if match := priceText.FindStringSubmatch(f.Displayed); match != nil && !strings.Contains(link, "alibaba.com/") {
		it.Price = match[1]
		if match[2] != "" {
			it.Price += "-" + match[2]
		}
		it.Currency = "CNY"
	}
	return it, true
}

func OwnerSession(input string, seconds int) Result {
	fail := func(code string) Result { return Result{Mode: "products", Error: code, Untrusted: true} }
	start, platform := sessionEntry(input)
	if start == "" || seconds < 1 || int64(seconds) > int64((1<<63-1)/time.Second) {
		return fail("invalid_session_target")
	}
	if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return fail("interactive_console_required")
	}
	path := browserPath()
	if path == "" {
		return fail("browser_unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	in := bufio.NewReader(os.Stdin)
	if consoleAnswer(ctx, in, os.Stderr, "仅本人操作。临时浏览器将直接访问 "+start+" 。如自行登录或选择图片，网站将收到相应信息。仅提取确认的商品字段。输入 OPEN 继续，其他输入取消。") != "OPEN" {
		return fail("session_cancelled")
	}
	release, ok := reserveBrowser()
	if !ok {
		return fail("browser_busy")
	}
	defer release()
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ExecPath(path), chromedp.Flag("headless", false), chromedp.Flag("disable-extensions", true), chromedp.Flag("disable-sync", true), chromedp.Flag("disable-popup-blocking", false), chromedp.Flag("renderer-process-limit", "2"), chromedp.Flag("incognito", true), chromedp.DisableGPU)
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer closeAlloc()
	tab, closeTab := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeTab()
	if chromedp.Run(tab, browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorDeny), chromedp.Navigate(start)) != nil {
		return fail("session_open_failed")
	}
	action := consoleAnswer(tab, in, os.Stderr, "请本人完成必要登录或在网站相机入口自行选图。识图结果页输入 MATCHES 提取商品链接，打开一件商品后输入 READ 读取详情。直接回车取消。")
	if action != "READ" && action != "MATCHES" {
		return fail("session_cancelled")
	}
	tabs, err := chromedp.Targets(tab)
	if err != nil {
		return fail("session_closed")
	}
	if action == "MATCHES" {
		if _, _, fixed := market(start); fixed != "" {
			return fail("session_product_changed")
		}
		var result *target.Info
		for _, t := range tabs {
			if t.Type != "page" || !visualOrigin(t.URL, platform) {
				continue
			}
			if result == nil || result.URL == start {
				result = t
			} else if t.URL != start {
				return fail("select_one_visual_page")
			}
		}
		if result == nil {
			return fail("no_approved_visual_page")
		}
		u, _ := url.Parse(result.URL)
		if consoleAnswer(tab, in, os.Stderr, "只读取 "+u.Hostname()+" 识图结果中的前三条商城商品标题和链接。输入 YES 确认。") != "YES" {
			return fail("session_cancelled")
		}
		surface, closeSurface := chromedp.NewContext(tab, chromedp.WithTargetID(result.TargetID))
		defer closeSurface()
		return collectVisual(surface, platform, result.URL)
	}
	var chosen *target.Info
	var link string
	for _, t := range tabs {
		if t.Type != "page" {
			continue
		}
		if canonical := approvedProduct(t.URL, platform, start); canonical != "" {
			if chosen != nil {
				return fail("select_one_product")
			}
			chosen = t
			link = canonical
		}
	}
	if chosen == nil {
		return fail("no_approved_product")
	}
	if consoleAnswer(tab, in, os.Stderr, "将只读取 "+link+" 的标题、商家和可见价格。输入 YES 授权本次读取。") != "YES" {
		return fail("session_cancelled")
	}
	product, closeProduct := chromedp.NewContext(tab, chromedp.WithTargetID(chosen.TargetID))
	defer closeProduct()
	var location string
	if chromedp.Run(product, chromedp.Location(&location)) != nil || approvedProduct(location, platform, start) != link {
		return fail("session_product_changed")
	}
	var fields sessionFields
	if chromedp.Run(product, chromedp.Evaluate(productFields, &fields)) != nil || approvedProduct(fields.URL, platform, start) != link {
		return fail("session_fields_unavailable")
	}
	it, ok := sessionItem(fields, link)
	if !ok {
		return fail("session_fields_unavailable")
	}
	return Result{Mode: "products", OK: true, Untrusted: true, Total: 1, ReadHosts: 1, Partial: it.Price == "", Items: []Item{it}, Stats: Stats{Calls: 1, Browsers: 1}, Sources: []Outcome{{Source: "owner_session", Count: 1}}, Notice: "仅本次本人授权的商品页字段，未核实库存和成交条件。"}
}
