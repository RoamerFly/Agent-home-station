package bilidesktop

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type catalogFixture struct {
	fixtureTransport
	total int
	pages []string
}

func (f *catalogFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != "/x/space/wbi/arc/search" {
		return f.fixtureTransport.RoundTrip(r)
	}
	q := r.URL.Query()
	page := q.Get("pn")
	f.pages = append(f.pages, page)
	first := 1
	if page == "2" {
		first = 51
	}
	var rows []string
	for n := first; n <= min(f.total, first+49); n++ {
		rows = append(rows, fmt.Sprintf(`{"mid":101,"aid":%d,"bvid":"BV%010d"}`, n, n))
	}
	raw := fmt.Sprintf(`{"code":0,"data":{"page":{"count":%d},"list":{"vlist":[%s]}}}`, f.total, strings.Join(rows, ","))
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))}, nil
}

func TestCatalogPauseReopenAndFinish(t *testing.T) {
	dir := t.TempDir()
	f := &catalogFixture{fixtureTransport: fixtureTransport{func(string) {}, func() bool { return false }}, total: 1}
	open := func() *Library {
		l := New(dir, func() error { return nil })
		l.client.Transport = f
		return l
	}
	l := open()
	call := func(q query) map[string]any {
		t.Helper()
		out, err := l.execute(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		return out.(map[string]any)
	}
	account := call(query{Action: "login", Cookie: "SESSDATA=fixture-first; bili_jct=fixture-csrf"})
	q := query{Action: "works", MID: "101", Revision: account["revision"].(string), Kind: "video", Cache: "sync"}
	if len(call(q)["items"].([]work)) != 1 {
		t.Fatal("missing initial list")
	}
	f.total = 51
	q.CatalogStep = "start"
	out := call(q)
	progress := object(out["catalog_progress"])
	if progress["read"] != 50 || out["items"] != nil {
		t.Fatal("partial list exposed", progress)
	}
	l.Close()
	l = open()
	defer l.Close()
	local := q
	local.CatalogStep, local.Cache = "", "local"
	cached := call(local)
	if len(cached["items"].([]work)) != 1 || object(cached["catalog_progress"])["cursor"] != progress["cursor"] {
		t.Fatal("lost old list or cursor")
	}
	q.CatalogStep = progress["cursor"].(string)
	f.total = 52
	if bad := call(q); bad["catalog_error"] == nil || len(bad["items"].([]work)) != 1 {
		t.Fatal("published changed catalogue")
	}
	f.total = 51
	final := call(q)
	if final["catalog_progress"] != nil || len(final["items"].([]work)) != 51 {
		t.Fatal("did not publish complete list")
	}
	if stale := call(q); stale["catalog_error"] == nil || stale["catalog_progress"] != nil || len(stale["items"].([]work)) != 51 {
		t.Fatal("accepted stale cursor")
	}
	if strings.Join(f.pages, ",") != "1,1,2,2" {
		t.Fatal("unexpected page reads", f.pages)
	}
}
