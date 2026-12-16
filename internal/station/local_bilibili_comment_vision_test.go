package station

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/mediadecode"
	"wechat-bot/internal/workbench/creatorledger"
)

func TestBiliImageOnlyMainCommentEntersCreatorRounds(t *testing.T) {
	b := ownBiliFixture(t, func(r *http.Request) string {
		if r.URL.Path == "/x/web-interface/view" {
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123}}}`
		}
		return `{"code":0,"data":{"page":{"count":2},"replies":[
{"rpid":"100","rcount":0,"root":0,"oid":42,"type":1,"mid":900,"content":{"message":"","pictures":[{"img_src":"//i0.hdslb.com/bfs/comment/fixture.gif"}]}},
{"rpid":"200","rcount":0,"root":0,"oid":42,"type":1,"mid":901,"content":{"message":""}}]}}`
	})
	const id = "BV1GJ411x7h7"
	targets := map[string]creatorReplyTarget{}
	events, err := b.collectCreatorWork(t.Context(), b.cookie(), "123", biliWorkItem{BVID: id}, targets)
	if err != nil || len(events) != 2 || events[0].ID != "100" || len(targets["100"].Chain[0].ImageURLs) != 1 ||
		events[1].ID != "200" || !events[1].CanLike || events[1].CanReply || len(targets) != 1 {
		t.Fatalf("incorrect eligibility for image-only and bodyless comments: %+v %v", events, err)
	}
	db, err := openCreatorLedger(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := reserveBiliReview(t.Context(), db, "fixture", id, events, targets); err != nil {
		t.Fatal(err)
	}
	var round creatorRound
	if err := db.QueryRow("SELECT round FROM event WHERE scope='fixture' AND id='100'").Scan(&round.ID); err != nil {
		t.Fatal(err)
	}
	if err := creatorledger.LoadComments(t.Context(), db, "fixture", &round); err != nil {
		t.Fatal(err)
	}
	a := creatorPlatformAccount{App: "bilibili", ID: "123"}
	got, err := b.replyTargetForEvent(t.Context(), a, round.Comments[0], nil)
	if err != nil || len(got.Chain[0].ImageURLs) != 1 || !strings.HasSuffix(got.Chain[0].ImageURLs[0], "fixture.gif") {
		t.Fatalf("attachment was not retained for the scheduler: %+v %v", got, err)
	}
	response := httptest.NewRecorder()
	a.Scope = "fixture"
	(&creatorAutomation{}).respondCreatorReview(response, t.Context(), db, a, id, "合成提示")
	var review struct {
		Items   []creatorComment `json:"items"`
		Missing int              `json:"missing"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &review); err != nil || response.Code != 200 ||
		review.Missing != 1 || len(review.Items) != 1 || len(review.Items[0].ImagePaths) != 1 {
		t.Fatalf("image-only review didn't return its local preview and pending count: %s", response.Body.String())
	}

	if wire, _ := json.Marshal(got); strings.Contains(string(wire), "fixture.gif") {
		t.Fatal("raw image URL exposed to the text model")
	}
}

func TestBiliGIFCommentSamplesFramesAndReusesObservation(t *testing.T) {
	if !mediadecode.Available() {
		t.Skip("FFmpeg unavailable")
	}
	home, _, requests := newStationVisionBridgeFixture(t)
	owner, err := home.applicationOwner()
	if err != nil {
		t.Fatal(err)
	}
	b := ownBiliFixture(t, func(*http.Request) string { return "" })
	home.biliWorkbench = b
	var data bytes.Buffer
	animation := gif.GIF{}
	for i := 0; i < 4; i++ {
		frame := image.NewPaletted(image.Rect(0, 0, 32, 32), color.Palette{color.Black, color.White})
		frame.Pix[i] = 1
		animation.Image = append(animation.Image, frame)
		animation.Delay = append(animation.Delay, 20)
	}
	if err := gif.EncodeAll(&data, &animation); err != nil {
		t.Fatal(err)
	}
	downloads := 0
	b.client.Transport = biliWorkbenchTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "i0.hdslb.com" || filepath.Ext(r.URL.Path) != ".gif" {
			t.Fatal("unexpected attachment route", r.URL)
		}
		downloads++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data.Bytes()))}, nil
	})
	home.projectTools.visionPost = func(_ context.Context, _ string, _ map[string]string, body json.RawMessage, _ int64, _ time.Duration) (json.RawMessage, error) {
		*requests++
		if bytes.Count(body, []byte("data:image/jpeg;base64,")) != 3 {
			t.Fatalf("expected three visual frames")
		}
		return json.RawMessage(`{"choices":[{"finish_reason":"stop","message":{"content":"synthetic visible image"}}],"usage":{"prompt_tokens":2,"completion_tokens":3}}`), nil
	}
	a := creatorPlatformAccount{App: "bilibili", Fish: owner.FishID, Owner: owner.ID, ID: "123", Cookie: b.cookie()}
	targets := []creatorReplyTarget{{ID: "100", Chain: []creatorCommentExcerpt{{ID: "100",
		ImageURLs: []string{"https://i0.hdslb.com/bfs/comment/sample.gif"},
	}}}}
	for range 2 {
		got, pending := attachBiliReplyImages(t.Context(), home, a, "BV1GJ411x7h7", targets)
		if pending != 0 || len(got) != 1 || got[0].Chain[0].ImageObservation != "synthetic visible image" {
			t.Fatalf("GIF observations: %+v, %d pending", got, pending)
		}
	}
	if downloads != 1 || *requests != 1 {
		t.Fatalf("image evidence was rechecked: downloads=%d requests=%d", downloads, *requests)
	}
	home.projectTools = nil
	got, pending := attachBiliReplyImages(t.Context(), home, a, "BV1GJ411x7h7", []creatorReplyTarget{
		{ID: "200", Chain: []creatorCommentExcerpt{{ImageURLs: []string{"https://i0.hdslb.com/bfs/comment/missing.png"}}}},
	})
	if len(got) != 0 || pending != 1 {
		t.Fatalf("image-only draft did not wait for unavailable vision: %+v %d", got, pending)
	}
}
