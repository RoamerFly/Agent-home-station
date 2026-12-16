package douyindesktop

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/workbench/publicationmedia"
)

const publicationRoute = "/api/local/media/douyin-drafts/"

type publicationSession struct {
	owner, revision, dir, book, profile string
	allowed                             bool
}

func (s *publicationService) session(revision string) (publicationSession, error) {
	l := s.library
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.session
	if l.life.Err() != nil || l.win != nil || a.Account == "" || a.Revision != revision {
		return publicationSession{}, errSession
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(a.Account)))
	return publicationSession{a.Account, a.Revision, filepath.Join(l.dir, "Publications", key), "videos-" + key + ".bin", l.profilePath(a.Profile), a.Publish}, nil
}

func (s *publicationService) previewURL(a publicationSession, id string) string {
	mac := hmac.New(sha256.New, s.secret)
	fmt.Fprintf(mac, "%s/%s/%s", a.owner, a.revision, id)
	return fmt.Sprintf("%s%x/%s", publicationRoute, mac.Sum(nil), id)
}

type materialBook map[string]apphost.PublicationArtifact

func (s *publicationService) materials(a publicationSession) (materialBook, error) {
	items := materialBook{}
	if e := s.library.read(a.book, &items); e != nil || items == nil {
		return nil, errStorage
	}
	return items, nil
}

func (s *publicationService) importVideo(ctx context.Context, a publicationSession, name string, r io.Reader, size int64) (apphost.PublicationArtifact, error) {
	return publicationmedia.Import(ctx, a.dir, name, r, size, true, func() error {
		_, e := s.session(a.revision)
		return e
	}, func(item apphost.PublicationArtifact) (apphost.PublicationArtifact, error) {
		l := s.library
		l.mu.Lock()
		defer l.mu.Unlock()
		if ctx.Err() != nil || l.life.Err() != nil || l.session.Revision != a.revision || l.win != nil {
			return item, errSession
		}
		items, e := s.materials(a)
		if e != nil {
			return item, e
		}
		if old, ok := items[item.ID]; ok && old.SHA256 == item.SHA256 && old.Bytes == item.Bytes {
			return old, nil
		}
		items[item.ID] = item
		return item, l.save(a.book, items)
	})
}

func (s *publicationService) preview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	reject := func() { http.NotFound(w, r) }
	if r.Header.Get("Sec-Fetch-Site") != "same-origin" || r.Header.Get("Sec-Fetch-Dest") != "video" {
		reject()
		return
	}
	l := s.library
	l.mu.Lock()
	rev := l.session.Revision
	l.mu.Unlock()
	a, e := s.session(rev)
	id := r.PathValue("id")
	if e != nil || !publicationmedia.ID.MatchString(id) || !hmac.Equal([]byte(r.URL.Path), []byte(s.previewURL(a, id))) {
		reject()
		return
	}
	items, e := s.materials(a)
	if e != nil || items[id].ID != id {
		reject()
		return
	}
	f, e := publicationmedia.Open(r.Context(), a.dir, items[id], false)
	if e != nil {
		reject()
		return
	}
	defer f.Close()
	if _, e = s.session(rev); e != nil {
		reject()
		return
	}
	w.Header().Set("Content-Type", "video/"+strings.TrimPrefix(strings.ToLower(filepath.Ext(items[id].Name)), "."))
	http.ServeContent(w, r, items[id].Name, time.Time{}, f)
}
