package webresearch

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"golang.org/x/net/html"
)

var browserGate = make(chan struct{}, 1)

func browserPath() string {
	for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), "C:/Program Files", "C:/Program Files (x86)"} {
		if !filepath.IsAbs(root) {
			continue
		}
		for _, rel := range []string{"Microsoft/Edge/Application/msedge.exe", "Google/Chrome/Application/chrome.exe"} {
			path := filepath.Join(root, rel)
			if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

// No user profile, cookies, user-supplied JavaScript, downloads or form actions.
// The browser has no direct network path. Only replay the captured document and
// same-origin public GET dependencies through the existing guarded reader.
func render(ctx context.Context, p page, q Request, e Engine) (*html.Node, error) {
	select {
	case browserGate <- struct{}{}:
		defer func() { <-browserGate }()
	case <-ctx.Done():
		return nil, errors.New("browser_busy")
	}
	release, ok := reserveBrowser()
	if !ok {
		return nil, errors.New("browser_busy")
	}
	defer release()
	path := browserPath()
	if path == "" {
		return nil, errors.New("browser_unavailable")
	}
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options, chromedp.ExecPath(path), chromedp.DisableGPU, chromedp.Flag("disable-popup-blocking", false),
		chromedp.Flag("proxy-server", "http://127.0.0.1:0"), chromedp.Flag("proxy-bypass-list", "<-loopback>"), chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND"),
		chromedp.Flag("disable-extensions", true), chromedp.Flag("disable-sync", true), chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disk-cache-size", "1"), chromedp.Flag("renderer-process-limit", "1"), chromedp.Flag("force-webrtc-ip-handling-policy", "disable_non_proxied_udp"))
	meter(ctx).browsers.Add(1)
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, options...)
	defer closeAlloc()
	tab, closeTab := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closeTab()
	origin, _ := url.Parse(p.final)
	var started atomic.Bool
	var resources atomic.Int32
	deps := make(chan struct{}, 3)
	chromedp.ListenTarget(tab, func(ev any) {
		req, ok := ev.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		go func() {
			state := chromedp.FromContext(tab)
			executor := cdp.WithExecutor(tab, state.Target)
			deny := func() { _ = fetch.FailRequest(req.RequestID, network.ErrorReasonBlockedByClient).Do(executor) }
			u, err := url.Parse(req.Request.URL)
			if err != nil || req.Request.Method != "GET" || !strings.EqualFold(u.Host, origin.Host) || u.Scheme != origin.Scheme || u.User != nil {
				deny()
				return
			}
			content := p
			if req.ResourceType == network.ResourceTypeDocument && !started.Swap(true) {
				content.kind = "text/html; charset=utf-8"
			} else {
				switch req.ResourceType {
				case network.ResourceTypeScript, network.ResourceTypeXHR, network.ResourceTypeFetch:
				default:
					deny()
					return
				}
				if resources.Add(1) > 16 {
					deny()
					return
				}
				select {
				case deps <- struct{}{}:
					defer func() { <-deps }()
				case <-tab.Done():
					return
				}
				var code string
				content, _, code = e.get(tab, req.Request.URL, q.Refresh)
				if code != "" || content.final != req.Request.URL || strings.ContainsAny(content.kind, "\r\n") {
					deny()
					return
				}
			}
			headers := []*fetch.HeaderEntry{
				{Name: "Content-Type", Value: content.kind},
				{Name: "Content-Security-Policy", Value: "sandbox allow-scripts allow-same-origin; default-src 'none'; script-src 'self' 'unsafe-inline'; connect-src 'self'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-src 'none'; worker-src 'none'"},
			}
			_ = fetch.FulfillRequest(req.RequestID, 200).WithResponseHeaders(headers).WithBody(base64.StdEncoding.EncodeToString(content.body)).Do(executor)
		}()
	})
	var result string
	steps := chromedp.Tasks{fetch.Enable(), chromedp.Navigate(p.final), chromedp.Sleep(320 * time.Millisecond)}
	if q.Expand {
		steps = append(steps, chromedp.Evaluate(`document.querySelectorAll("details:not([open])").forEach(n=>n.open=true)`, nil))
	}
	for i := 0; i < q.Scroll; i++ {
		if i == 0 {
			if err := chromedp.Run(tab, steps); err != nil {
				return nil, errors.New("browser_render_failed")
			}
			steps = nil
		}
		if err := chromedp.Run(tab, chromedp.Evaluate(`window.scrollBy(0,innerHeight)`, nil), chromedp.Sleep(160*time.Millisecond)); err != nil {
			return nil, errors.New("browser_scroll_failed")
		}
	}
	steps = append(steps, chromedp.Evaluate(`(()=>{if(location.protocol.endsWith("-error:")||document.getElementById("main-frame-error"))return "browser_error_page";let s=document.documentElement.outerHTML;return s.length<=4194304?s:""})()`, &result))
	if err := chromedp.Run(tab, steps); err != nil || !started.Load() || result == "" || len(result) > 4<<20 {
		return nil, errors.New("browser_render_failed")
	}
	if result == "browser_error_page" {
		return nil, errors.New("browser_error_page")
	}
	if code := blocked(p.final, []byte(result)); code != "" {
		return nil, errors.New(code)
	}
	root, err := html.Parse(strings.NewReader(result))
	if err != nil {
		return nil, errors.New("browser_parse_failed")
	}
	return root, nil
}
