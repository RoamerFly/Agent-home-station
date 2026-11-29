//go:build windows

package stationbrowser

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCreatorWorksListRequestSelection(t *testing.T) {
	listener := newCreatorReceiptListener(DouyinCreatorManageURL, "session")
	for _, tc := range []struct {
		query string
		want  bool
	}{
		{"status=0&count=1&max_cursor=0", false},
		{"status=0&count=12&max_cursor=0", true},
		{"status=0&count=2&max_cursor=0", true},
		{"status=1&count=12&max_cursor=0", false},
		{"status=0&count=12&count=1", false},
		{"count=12&max_cursor=0", false},
	} {
		got := listener.worksListEndpoint("https://creator.douyin.com/janus/douyin/creator/pc/work_list?" + tc.query)
		if got != tc.want {
			t.Fatalf("request %q: got %t, want %t", tc.query, got, tc.want)
		}
	}
	if listener.worksListEndpoint("https://www.douyin.com/janus/douyin/creator/pc/work_list?status=0&count=12") {
		t.Fatal("another origin matched the creator request")
	}
}

func TestCreatorWorksNativeScrollLoadsNextResponse(t *testing.T) {
	if !Available() {
		t.Skip("Edge unavailable")
	}
	_, first := syntheticCreatorWork(t)
	first["author"] = map[string]string{"uid": "123456789012345678"}
	_, second := syntheticCreatorWork(t)
	second["aweme_id"] = "7391234567890123457"
	second["status"].(map[string]any)["aweme_id"] = second["aweme_id"]
	second["author"] = first["author"]
	var firstCalls, secondCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/creator-micro/content/manage":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><main style="width:500px;height:180px;overflow-y:auto"><div style="height:600px">无关的滚动区域</div></main><script>
fetch('/janus/douyin/creator/pc/work_list?status=0&count=12&cursor=first').then(()=>setTimeout(()=>{
const wrapper=document.createElement('div'); wrapper.className='manage-v2-list-synthetic';
wrapper.innerHTML='<div id="works" class="list-scroll-synthetic" style="width:500px;height:180px;overflow-y:auto"><section id="cards"></section><div class="load-more-synthetic"><div>加载中…</div></div></div>';
document.body.append(wrapper);
const list=document.querySelector('#works'), cards=document.querySelector('#cards');
for(let i=0;i<12;i++){const card=document.createElement('div');card.style.height='60px';card.textContent='合成作品 '+i;cards.append(card)}
let loading=false;
list.addEventListener('wheel',event=>{if(loading||event.deltaY<=0||list.scrollHeight<=list.clientHeight+1)return;
loading=true;fetch('/janus/douyin/creator/pc/work_list?status=0&count=12&cursor=second')});
},1500));
</script>`))
		case "/janus/douyin/creator/pc/work_list":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("cursor") == "second" {
				secondCalls.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 0, "has_more": false, "max_cursor": "2", "aweme_list": []any{second}})
			} else {
				firstCalls.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 0, "has_more": true, "max_cursor": "1", "aweme_list": []any{first}})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	read := func(input DouyinCreatorWorksRequest) (DouyinCreatorWorksPage, error) {
		return readDouyinCreatorWorks(t.Context(), filepath.Join(t.TempDir(), "profile"),
			server.URL+"/creator-micro/content/manage", input, func() error { return nil }, true)
	}
	firstPage, err := read(DouyinCreatorWorksRequest{})
	if err != nil || len(firstPage.Works) != 1 || firstPage.Works[0].ID != first["aweme_id"] || !firstPage.HasMore {
		t.Fatalf("first page = %+v, err = %v", firstPage, err)
	}
	secondPage, err := read(DouyinCreatorWorksRequest{Page: 1, PreviousAccount: firstPage.Account, PreviousPageKey: firstPage.PageKey})
	if err != nil || len(secondPage.Works) != 1 || secondPage.Works[0].ID != second["aweme_id"] || secondPage.HasMore ||
		firstCalls.Load() != 2 || secondCalls.Load() != 1 {
		t.Fatalf("scroll page = %+v, err = %v, requests = %d/%d", secondPage, err, firstCalls.Load(), secondCalls.Load())
	}
}

func TestCreatorWorksRetriesTemporaryAccessRejection(t *testing.T) {
	if !Available() {
		t.Skip("Edge unavailable")
	}
	_, work := syntheticCreatorWork(t)
	work["author"] = map[string]string{"uid": "123456789012345678"}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/creator-micro/content/manage":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><script>fetch('/janus/douyin/creator/pc/work_list?status=0&count=12')</script>`))
		case "/janus/douyin/creator/pc/work_list":
			w.Header().Set("Content-Type", "application/json")
			if calls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"status_code":8}`))
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 0, "has_more": false, "aweme_list": []any{work}})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	page, err := readDouyinCreatorWorks(t.Context(), filepath.Join(t.TempDir(), "profile"),
		server.URL+"/creator-micro/content/manage", DouyinCreatorWorksRequest{}, func() error { return nil }, true)
	if err != nil || len(page.Works) != 1 || calls.Load() != 2 {
		t.Fatalf("retry returned %d works, err=%v, list calls=%d", len(page.Works), err, calls.Load())
	}
}

type creatorWorksAdvanceFixture struct {
	listener       *creatorReceiptListener
	first          DouyinCreatorWorksPage
	next           DouyinCreatorWorksPage
	duplicateFirst bool
	advanced       bool
}

func TestCreatorWorksAcceptsLaterResponseAfterTemporaryRejection(t *testing.T) {
	listener := &creatorReceiptListener{worksSerial: 1, worksError: ErrCreatorWorksAccessRejected}
	fixture := &creatorWorksAdvanceFixture{listener: listener, advanced: true}
	want := DouyinCreatorWorksPage{Account: "synthetic-account", PageKey: "first", PageIDs: []string{"100"}, Works: []DouyinCreatorWork{{ID: "100"}}, CoverageKnown: true}
	go func() {
		time.Sleep(150 * time.Millisecond)
		listener.mu.Lock()
		listener.worksPage, listener.worksError = want, nil
		listener.worksSerial++
		listener.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var got DouyinCreatorWorksPage
	in := CreatorPublicationRequest{Submitted: true, worksRequest: &DouyinCreatorWorksRequest{}, worksPage: &got}
	if err := awaitCreatorWorks(ctx, fixture, "session", 1, DouyinCreatorManageURL, in, func() error { return nil }, listener); err != nil || got.PageKey != want.PageKey {
		t.Fatalf("later works = %+v, err = %v", got, err)
	}
}

func (f *creatorWorksAdvanceFixture) Call(_ context.Context, _, method string, params any, result any) error {
	if method == "Runtime.evaluate" {
		input, _ := params.(map[string]any)
		expression, _ := input["expression"].(string)
		clicked := strings.Contains(expression, `"works-next"`)
		if clicked && !f.advanced {
			if f.duplicateFirst {
				f.listener.recordWorksResult(f.first, nil)
			}
			f.listener.recordWorksResult(f.next, nil)
			f.advanced = true
		}
		putReaderResult(result, map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"clicked": clicked}}})
	}
	return nil
}
func (f *creatorWorksAdvanceFixture) Events() <-chan cdpEvent { return nil }
func (f *creatorWorksAdvanceFixture) Close() error            { return nil }

func TestCreatorWorksSkipsRepeatedFirstPageBeforeNextResponse(t *testing.T) {
	const account = "synthetic-account"
	first := DouyinCreatorWorksPage{Account: account, PageKey: "first", PageIDs: []string{"100"}, MaxCursor: "10", HasMore: true, CoverageKnown: true}
	next := DouyinCreatorWorksPage{Account: account, PageKey: "second", PageIDs: []string{"101"}, MaxCursor: "9", CoverageKnown: true}
	listener := &creatorReceiptListener{worksPage: first, worksSerial: 1}
	fixture := &creatorWorksAdvanceFixture{listener: listener, first: first, next: next, duplicateFirst: true}
	var output DouyinCreatorWorksPage
	in := CreatorPublicationRequest{Submitted: true, worksRequest: &DouyinCreatorWorksRequest{
		Page: 1, PreviousAccount: account, PreviousPageKey: first.PageKey,
	}, worksPage: &output}
	if err := awaitCreatorWorks(t.Context(), fixture, "session", 1, DouyinCreatorManageURL, in,
		func() error { return nil }, listener); err != nil || output.PageKey != next.PageKey {
		t.Fatalf("next page = %+v, err = %v", output, err)
	}
}

func TestCreatorWorksKeepsSuccessiveResponseOrder(t *testing.T) {
	listener := &creatorReceiptListener{}
	first := DouyinCreatorWorksPage{PageKey: "first"}
	second := DouyinCreatorWorksPage{PageKey: "second"}
	listener.recordWorksResult(first, nil)
	listener.recordWorksResult(second, nil)
	page, serial, err := listener.worksResultAfter(0)
	if err != nil || serial != 1 || page.PageKey != first.PageKey {
		t.Fatalf("first response = %q, serial = %d, err = %v", page.PageKey, serial, err)
	}
	page, serial, err = listener.worksResultAfter(serial)
	if err != nil || serial != 2 || page.PageKey != second.PageKey {
		t.Fatalf("second response = %q, serial = %d, err = %v", page.PageKey, serial, err)
	}
}

func TestCreatorWorksRejectsOverlappingPageAndStalledCursor(t *testing.T) {
	const account = "synthetic-account"
	first := DouyinCreatorWorksPage{Account: account, PageKey: "first", PageIDs: []string{"100"}, MaxCursor: "10", HasMore: true, CoverageKnown: true}
	for _, tc := range []struct {
		name string
		next DouyinCreatorWorksPage
		want error
	}{
		{"continuous", DouyinCreatorWorksPage{Account: account, PageKey: "second", PageIDs: []string{"101"}, MaxCursor: "9", CoverageKnown: true}, nil},
		{"overlap", DouyinCreatorWorksPage{Account: account, PageKey: "second", PageIDs: []string{"100", "101"}, MaxCursor: "9", CoverageKnown: true}, ErrCreatorWorksChanged},
		{"stalled cursor", DouyinCreatorWorksPage{Account: account, PageKey: "second", PageIDs: []string{"101"}, MaxCursor: "10", HasMore: true, CoverageKnown: true}, ErrCreatorWorksChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener := &creatorReceiptListener{worksPage: first, worksSerial: 1}
			fixture := &creatorWorksAdvanceFixture{listener: listener, next: tc.next}
			var output DouyinCreatorWorksPage
			in := CreatorPublicationRequest{Submitted: true, worksRequest: &DouyinCreatorWorksRequest{
				Page: 1, PreviousAccount: account, PreviousPageKey: first.PageKey,
			}, worksPage: &output}
			err := awaitCreatorWorks(t.Context(), fixture, "session", 1, DouyinCreatorManageURL, in,
				func() error { return nil }, listener)
			if !errors.Is(err, tc.want) || tc.want == nil && (err != nil || output.PageKey != tc.next.PageKey) {
				t.Fatalf("page = %+v, err = %v", output, err)
			}
		})
	}
}

func TestCreatorWorksDistinguishesFirstAndNextMissingResponses(t *testing.T) {
	for _, tc := range []struct {
		name string
		page int
		want error
	}{
		{"first list", 0, ErrCreatorWorksListNotObserved},
		{"next list", 1, ErrCreatorWorksNextUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener := &creatorReceiptListener{}
			if tc.page == 1 {
				listener.worksPage = DouyinCreatorWorksPage{Account: "synthetic-account", PageKey: "first", PageIDs: []string{"100"}, HasMore: true, CoverageKnown: true}
				listener.worksSerial = 1
			}
			fixture := &creatorWorksAdvanceFixture{listener: listener, advanced: true}
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			var output DouyinCreatorWorksPage
			in := CreatorPublicationRequest{Submitted: true, worksRequest: &DouyinCreatorWorksRequest{
				Page: tc.page, PreviousAccount: "synthetic-account", PreviousPageKey: "first",
			}, worksPage: &output}
			err := awaitCreatorWorks(ctx, fixture, "session", 1, DouyinCreatorManageURL, in,
				func() error { return nil }, listener)
			if !errors.Is(err, tc.want) {
				t.Fatalf("missing page %d = %v, want %v", tc.page, err, tc.want)
			}
			if tc.page == 1 && !strings.HasPrefix(CreatorWorksNextSummary(err), "next:no_next_response ") {
				t.Fatalf("missing next-response diagnostic: %q", CreatorWorksNextSummary(err))
			}
		})
	}
}

func TestCreatorWorksNextDiagnosticSummaryUsesFixedReasonAndCounts(t *testing.T) {
	for _, reason := range []string{"entry_not_ready", "wheel_dispatch_failed", "no_next_response"} {
		err := &creatorWorksNextFailure{reason: reason, managed: 1, scrollable: 0, wheels: 2,
			requests: 3, filtered: 2, responses: 1}
		want := "next:" + reason + " m1/r0/w2/q3/f2/a1"
		if !errors.Is(err, ErrCreatorWorksNextUnavailable) || CreatorWorksNextSummary(err) != want {
			t.Fatalf("diagnostic = %q, want %q", CreatorWorksNextSummary(err), want)
		}
	}
	if CreatorWorksNextSummary(ErrCreatorWorksNextUnavailable) != "" {
		t.Fatal("plain error unexpectedly has diagnostic detail")
	}
}
