package webresearch

import (
	"strings"
	"testing"
)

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

func TestPublicOnlyManualNotice(t *testing.T) {
	const base = "https://public.test/"
	e := Engine{Read: mock(map[string]string{base: "<title>Log in - Example</title><p>Private wall</p>", base + "v": "<title>人机验证</title>", base + "ok": "<title>登录方法说明</title><p>Public article</p>"})}
	q := Request{Mode: "page", URLs: []string{base, base + "v"}}
	r := e.Run(t.Context(), q)
	if r.OK || r.Error != "product_login_required" || r.Stats.Reads != 2 || r.Stats.Browsers != 0 || !strings.Contains(r.Notice, "自己的浏览器") {
		t.Fatal(r)
	}
	q.URLs = append(q.URLs, base+"ok")
	r = e.Run(t.Context(), q)
	if !r.OK || !r.Partial || len(r.Items) != 1 || r.Items[0].URL != base+"ok" || !strings.Contains(r.Notice, "自行") && !strings.Contains(r.Notice, "自己的浏览器") {
		t.Fatal(r)
	}
}
func TestRenderedLoginRequiresManualAction(t *testing.T) {
	if browserPath() == "" {
		t.Skip("browser unavailable")
	}
	const p = "https://public.test/verify"
	e := Engine{Read: mock(map[string]string{p: "<main>wait</main><script>document.title='Sign in'</script>"})}
	r := e.Run(t.Context(), Request{Mode: "page", URLs: []string{p}, Render: "auto"})
	if r.OK || r.Error != "product_login_required" || r.Stats.Browsers != 1 || len(browserGate) != 0 || !strings.Contains(r.Notice, "自己的浏览器") {
		t.Fatal(r)
	}
}
