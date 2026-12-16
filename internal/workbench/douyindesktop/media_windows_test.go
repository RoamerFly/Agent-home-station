package douyindesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sb "wechat-bot/internal/stationbrowser"
)

func TestPreviewBindingAndCancel(t *testing.T) {
	l, e := New(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	const owner = "test-owner"
	l.session = session{Account: owner, Revision: "first", Profile: "temporary"}
	page := fixturePage(owner, 0)
	var c catalog
	if c.add(page, true) != nil || c.add(fixturePage(owner, 1), false) != nil {
		t.Fatal("catalog")
	}
	rows := l.previewRows(c)
	mux := http.NewServeMux()
	l.RegisterMedia(mux)
	fetch := func(path, dest string) *httptest.ResponseRecorder {
		method := "GET"
		if dest == "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Sec-Fetch-Dest", dest)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	path := rows[0].Base + "/video"
	if fetch(strings.Replace(path, rows[0].ID, rows[1].ID, 1), "video").Code != 403 {
		t.Fatal("substituted ID")
	}
	if fetch(path, "image").Code != 403 {
		t.Fatal("wrong destination")
	}
	l.web.works = func(ctx context.Context, profile string, q sb.DouyinCreatorWorksRequest, check func() error) (sb.DouyinCreatorWorksPage, error) {
		if q.Page == 1 {
			return fixturePage(owner, 1), nil
		}
		return page, nil
	}
	l.web.video = func(context.Context, string, string, func() error) (sb.DouyinWebMedia, error) {
		t.Fatal("read without proof")
		return sb.DouyinWebMedia{}, nil
	}
	for _, mutate := range []func(){
		func() { page.Account = "another" },
		func() { page.PageKey = "changed" },
		func() { page.Works[0].Visibility = "私密" },
		func() { page.Works[0].Reviewing = true },
		func() { page.Works[0].ReviewStatus = "unknown" },
		func() { page.Works[0].Video = false },
	} {
		page = fixturePage(owner, 0)
		mutate()
		if fetch(path, "video").Code == 200 {
			t.Fatal("stale work")
		}
	}
	page = fixturePage(owner, 0)
	galleryPath := rows[1].Base + "/gallery"
	l.web.live = func(context.Context, string, string, int, func() error) ([]string, error) {
		return []string{"", "private-motion"}, nil
	}
	sample := sb.DouyinWebMedia{ContentType: "video/mp4", Data: []byte("0000ftyp0000")}
	l.web.motion = func(ctx context.Context, url string, check func() error) (sb.DouyinWebMedia, error) {
		if url != "private-motion" {
			t.Fatal("wrong clip")
		}
		return sample, nil
	}
	w := fetch(galleryPath, "")
	var images struct {
		Items []struct{ Image, Motion string }
	}
	if w.Code != 200 || strings.Contains(w.Body.String(), "private") || json.Unmarshal(w.Body.Bytes(), &images) != nil || len(images.Items) != 2 || images.Items[0].Motion != "" {
		t.Fatal(w.Body.String())
	}
	motion := images.Items[1].Motion
	if fetch(motion, "video").Code != 200 {
		t.Fatal("motion missing")
	}
	if fetch(galleryPath, "").Code != 200 || fetch(motion, "video").Code == 200 {
		t.Fatal("old clip still readable")
	}
	if validPhoto(sample) || validMovie(sb.DouyinWebMedia{Data: []byte("<html>"), ContentType: "video/mp4"}) {
		t.Fatal("invalid content")
	}
	started := make(chan struct{})
	l.web.video = func(ctx context.Context, profile, id string, check func() error) (sb.DouyinWebMedia, error) {
		close(started)
		<-ctx.Done()
		return sample, nil
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- fetch(path, "video") }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no request")
	}
	l.mu.Lock()
	_, e = l.handle(t.Context(), request{Action: "disconnect", Revision: "first"})
	l.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	select {
	case w = <-result:
		if w.Code == 200 || bytes.Contains(w.Body.Bytes(), sample.Data) {
			t.Fatal("late media")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("revocation did not interrupt download")
	}
	if fetch(path, "video").Code != 403 {
		t.Fatal("stale ticket")
	}
}
