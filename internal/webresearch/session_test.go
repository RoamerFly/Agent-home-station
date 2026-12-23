package webresearch

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

func TestSessionIdentity(t *testing.T) {
	const offer = "https://detail.1688.com/offer/1234567.html"
	for _, raw := range []string{"http://detail.1688.com/offer/1234567.html", "https://localhost/", "file:///tmp", "https://detail.1688.com.other.test/offer/1234567.html", "https://user@example.test/"} {
		if s, _ := sessionEntry(raw); s != "" {
			t.Fatal("accepted bad session")
		}
	}
	start, platform := sessionEntry(offer + "?tracking=sensitive")
	if start != offer || platform != "1688" || approvedProduct(offer, platform, start) != offer {
		t.Fatal("lost original approval")
	}
	for _, u := range []string{"https://item.taobao.com/item.htm?id=1234567", "https://detail.1688.com/offer/7654321.html", "https://login.1688.com/offer/1234567.html"} {
		if approvedProduct(u, platform, start) != "" {
			t.Fatal(u)
		}
	}
	if visualOrigin("https://lens.google.com.example.test/results", "lens") || visualOrigin("https://login.taobao.com/", "taobao") || visualOrigin("https://www.google.com/mail", "lens") {
		t.Fatal("wrong visual surface")
	}
}

func TestSessionSyntheticBrowser(t *testing.T) {
	if browserPath() == "" {
		t.Skip("Windows browser unavailable")
	}
	release, ok := reserveBrowser()
	if !ok {
		t.Fatal("slot unavailable")
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ExecPath(browserPath()), chromedp.DisableGPU, chromedp.Flag("incognito", true), chromedp.Flag("proxy-server", "http://127.0.0.1:0"), chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND"))
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer closeAlloc()
	tab, closeTab := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeTab()
	const visual = "https://s.1688.com/synthetic"
	const link = "https://detail.1688.com/offer/1234567.html"
	docs := map[string]string{
		visual:         `<a href="https://detail.1688.com/offer/1234567.html?tracking=private">测试商品</a><a href="https://outside.test/private">ignore</a><input value="no-export">`,
		link:           `<h1>样例贴片</h1><span class="price-text">￥3.50</span><span class="shop-name">样例店</span><input value="no-export">`,
		link + "?wall": `<title>验证</title><h1>请登录</h1><input type="password">`,
	}
	chromedp.ListenTarget(tab, func(event any) {
		ev, ok := event.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		go func() {
			ex := cdp.WithExecutor(tab, chromedp.FromContext(tab).Target)
			doc, ok := docs[ev.Request.URL]
			if !ok {
				_ = fetch.FailRequest(ev.RequestID, network.ErrorReasonBlockedByClient).Do(ex)
				return
			}
			_ = fetch.FulfillRequest(ev.RequestID, 200).WithResponseHeaders([]*fetch.HeaderEntry{{Name: "Content-Type", Value: "text/html;charset=utf-8"}}).WithBody(base64.StdEncoding.EncodeToString([]byte(doc))).Do(ex)
		}()
	})
	if err := chromedp.Run(tab, browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorDeny), fetch.Enable(), chromedp.Navigate(visual)); err != nil {
		t.Fatal(err)
	}
	r := collectVisual(tab, "1688", visual)
	if !r.OK || len(r.Items) != 1 || r.Items[0].URL != link || r.Items[0].Title != "测试商品" {
		t.Fatal(r)
	}
	var f sessionFields
	if err := chromedp.Run(tab, chromedp.Navigate(link), chromedp.Evaluate(productFields, &f)); err != nil {
		t.Fatal(err)
	}
	it, ok := sessionItem(f, link)
	if !ok || it.Title != "样例贴片" || it.Seller != "样例店" || it.Price != "3.50" || strings.Contains(it.Title, "no-export") {
		t.Fatal(it)
	}
	if collectVisual(tab, "1688", visual).OK {
		t.Fatal("wrong destination")
	}
	var wall *sessionFields
	if err := chromedp.Run(tab, chromedp.Navigate(link+"?wall"), chromedp.Evaluate(productFields, &wall)); err != nil || wall != nil {
		t.Fatal(err, wall)
	}
}

func TestRenderedErrorMustNotCount(t *testing.T) {
	if browserPath() == "" {
		t.Skip("Windows browser unavailable")
	}
	const link = "https://shop.test/blocked"
	engine := Engine{Read: mock(map[string]string{link: `<main>wait</main><script>document.body.className='net'+'error';document.body.innerHTML='<div id="main-'+'frame-error">denied</div>'</script>`})}
	r := engine.Run(t.Context(), Request{Mode: "page", URLs: []string{link}, Render: "auto"})
	if r.OK || r.Error != "browser_error_page" || r.Stats.Browsers != 1 || r.ReadHosts != 0 || len(browserGate) != 0 {
		t.Fatal(r)
	}
}
