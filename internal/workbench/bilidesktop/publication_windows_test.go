package bilidesktop

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/hostfile"
)

func TestPublicationSnapshotAndLogin(t *testing.T) {
	l, a, _, _ := cleanupFixture(t)
	ctx := t.Context()
	media := []byte("\x00\x00\x00\x14ftypisomsynthetic")
	ingest := func(name string, data []byte) (apphost.PublicationArtifact, error) {
		return l.importMaterial(ctx, a, name, bytes.NewReader(data), int64(len(data)))
	}
	for _, name := range []string{"../a.mp4", "C:\\b.mp4", "other.mov", "x:foo.mp4"} {
		if _, e := ingest(name, media); e == nil {
			t.Fatal(name)
		}
	}
	if _, e := ingest("a.mp4", []byte("not-a-real-video")); e == nil {
		t.Fatal("accepted invalid header")
	}
	m, e := ingest("成片 1.mp4", media)
	if e != nil {
		t.Fatal(e)
	}
	s := &publicationService{library: l}
	reg := s.app(a).Registration()
	q := publicationQuery{Key: "test-owner-draft", ArtifactIDs: []string{m.ID}}
	q.Title = "成片 1"
	q.AppID = "bilibili"
	draft, e := l.publication(ctx, a, reg, "draft", q)
	if e != nil {
		t.Fatal(e)
	}
	job := draft.(apphost.PublicationView)
	retry, e := l.publication(ctx, a, reg, "draft", q)
	if e != nil || retry.(apphost.PublicationView).JobID != job.JobID {
		t.Fatal(e, retry)
	}
	q.JobID = job.JobID
	if _, e = l.publication(ctx, a, reg, "approve", q); e == nil {
		t.Fatal("approval without a grant")
	}
	if _, e = l.publication(ctx, a, reg, "submit", q); e == nil {
		t.Fatal("bypassed approval")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+MediaPath+"{key}/{id}/{kind}", l.Media)
	l.RegisterPublications(mux)
	preview := l.previewURL(a, m.ID)
	get := func(site string) int {
		req := httptest.NewRequest("GET", preview, nil)
		req.Header.Set("Sec-Fetch-Site", site)
		req.Header.Set("Range", "bytes=4-7")
		resp := httptest.NewRecorder()
		mux.ServeHTTP(resp, req)
		if resp.Code == 206 && resp.Body.String() != "ftyp" {
			t.Fatal("wrong range")
		}
		return resp.Code
	}
	if get("same-origin") != 206 || get("cross-site") != 403 {
		t.Fatal("incorrect preview access")
	}
	path := filepath.Join(l.publicationDir(a), m.ID+".mp4")
	media[len(media)-1] ^= 1
	if e = os.WriteFile(path, media, 0600); e != nil {
		t.Fatal(e)
	}
	for _, op := range []string{"review", "approve"} {
		if _, e = l.publication(ctx, a, reg, op, q); !errors.Is(e, errMaterial) {
			t.Fatal("changed media", op, e)
		}
	}
	release, e := hostfile.TryLock(filepath.Join(l.dir, "publication.lock"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = l.replace(account{})
	release()
	if e == nil {
		t.Fatal("login changed during submission")
	}
	if _, e = l.replace(a); e != nil {
		t.Fatal(e)
	}
	if get("same-origin") != 403 {
		t.Fatal("old preview after login")
	}
	req := httptest.NewRequest("POST", "/api/publishing/materials?mid="+a.MID+"&login="+a.Revision, nil)
	resp := httptest.NewRecorder()
	mux.ServeHTTP(resp, req)
	if resp.Code != 409 {
		t.Fatal("stale session")
	}
	if _, e = l.importMaterial(context.Background(), a, "stale.mp4", bytes.NewReader(media), int64(len(media))); !errors.Is(e, errChanged) {
		t.Fatal(e)
	}
}
