package webresearch

import (
	"context"
	"net/url"
	"strings"

	"github.com/chromedp/chromedp"
)

// The owner selects their own image in the site's UI. No local path, query
// image, browser credentials, full page text or private result URL is exported.
func visualOrigin(raw, platform string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	h := u.Hostname()
	switch platform {
	case "1688":
		return h == "s.1688.com" || h == "photobank.1688.com" || h == "www.1688.com"
	case "taobao":
		return h == "s.taobao.com" || h == "www.taobao.com"
	case "alibaba":
		return h == "www.alibaba.com" || h == "image.alibaba.com"
	case "lens":
		return h == "lens.google.com" || h == "www.google.com" && u.Path == "/search"
	}
	return false
}

const visibleMatches = `(()=>{
 if(document.querySelector('input[type=password],#main-frame-error,body.neterror,#captcha-form')||/登录|验证|访问异常|captcha|sign in/i.test(document.title))return null;
 const rows=[],seen=new Set();
 for(const a of document.querySelectorAll('a[href]')){
  if(!a.getClientRects().length)continue;
  let u;try{u=new URL(a.href)}catch{continue;}
  if(u.protocol!=='https:'||!/(^|\.)(1688|alibaba|taobao|tmall)\.com$/i.test(u.hostname))continue;
  if(!/\/offer\/\d+\.html$|\/product-detail\/[^/]+\.html$|\/item\.htm$/.test(u.pathname))continue;
  const key=u.origin+u.pathname+(u.pathname.endsWith('item.htm')?'?id='+u.searchParams.get('id'):'');
  if(seen.has(key))continue;
  const title=(a.title||a.querySelector('img')?.alt||a.innerText||'').trim().slice(0,100);
  if(!title)continue;
  seen.add(key); rows.push({url:key,title});
  if(rows.length===3)break;
 }
 return {location:location.href,rows};
})()`

func collectVisual(tab context.Context, platform string, expected string) Result {
	r := Result{Mode: "products", Stats: Stats{Calls: 1, Browsers: 1, Limit: 3}, Untrusted: true, Notice: "由本人在网站选图，仅读取所选结果页的前三个可识别商品链接，需核实款式和价格。"}
	var before string
	if chromedp.Run(tab, chromedp.Location(&before)) != nil || !visualOrigin(before, platform) || before != expected {
		r.Error = "unapproved_visual_origin"
		return r
	}
	var snapshot struct {
		Location string
		Rows     []struct{ URL, Title string }
	}
	if chromedp.Run(tab, chromedp.Evaluate(visibleMatches, &snapshot)) != nil || snapshot.Location != before {
		r.Error = "visual_page_unavailable"
		return r
	}
	seen := map[string]bool{}
	for _, v := range snapshot.Rows {
		link := approvedProduct(v.URL, platform, "")
		if link == "" || seen[link] || strings.TrimSpace(v.Title) == "" {
			continue
		}
		_, sku, _ := market(link)
		r.Items = append(r.Items, Item{Title: clip(v.Title, 100), SKU: sku, URL: link, Sources: []string{"visual_portal"}, Evidence: "lead"})
		seen[link] = true
		if len(r.Items) == 3 {
			break
		}
	}
	r.Total = len(r.Items)
	r.Sources = []Outcome{{Source: "visual_portal", Count: r.Total}}
	r.OK = r.Total > 0
	if !r.OK {
		r.Error = "no_visible_product_links"
	}
	r.Stats.Output = estimate(r)
	return r
}
