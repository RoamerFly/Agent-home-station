package bilidesktop

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wechat-bot/internal/workbench/biliplatform"
)

type artwork struct {
	Source string
	MIME   string
	Image  []byte
}

// Only explicit catalog refreshes can contact image hosts. A cover failure
// leaves the previous copy usable, independently of the catalog.
func (l *Library) syncCovers(ctx context.Context, db *sql.DB, mid string, works []work) int {
	var failures atomic.Int64
	tasks := make(chan *work)
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for item := range tasks {
				if err := l.syncCover(ctx, db, mid, item); err != nil {
					failures.Add(1)
				}
			}
		})
	}
	for i := range works {
		item := &works[i]
		if ctx.Err() != nil {
			break
		}
		if item.source != "" {
			tasks <- item
		}
	}
	close(tasks)
	group.Wait()
	return int(failures.Load())
}

func (l *Library) syncCover(ctx context.Context, db *sql.DB, mid string, item *work) error {
	var old artwork
	at, e := l.cache(ctx, db, mid, "cover", item.ID, &old, false)
	item.HasCover = e == nil && at != 0
	u, err := biliplatform.CoverURL(item.source)
	if err != nil {
		return err
	}
	if item.HasCover && old.Source == u.String() {
		return nil
	}
	mime, img, err := biliplatform.ReadImage(ctx, l.client, u, "cover")
	if err != nil {
		return err
	}
	if len(img) == 0 {
		return errors.New("空封面")
	}
	_, err = l.cache(ctx, db, mid, "cover", item.ID, artwork{u.String(), mime, img}, true)
	if err == nil {
		item.HasCover = true
	}
	return err
}

// A media element cannot attach the desktop POST header. Issue a temporary
// per-process, per-login, per-work path only to the authenticated catalog.
func (l *Library) ticket(a account, id string) string {
	h := hmac.New(sha256.New, []byte(l.binding))
	fmt.Fprintf(h, "%s\x00%s\x00%s", a.MID, a.Revision, id)
	return hex.EncodeToString(h.Sum(nil))
}

const MediaPath = "/api/local/media/"

func (l *Library) Media(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, kind := r.PathValue("id"), r.PathValue("kind")
	a, err := l.session()
	if kind == "publication" {
		if err != nil || a.MID == "" || r.Method != http.MethodGet || r.Header.Get("Sec-Fetch-Site") != "same-origin" || !hmac.Equal([]byte(l.ticket(a, "publication/"+id)), []byte(r.PathValue("key"))) {
			http.Error(w, "素材访问已失效", http.StatusForbidden)
			return
		}
		l.previewPublication(w, r, a, id)
		return
	}
	if err == nil && a.MID != "" && r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Site") == "same-origin" && strings.HasPrefix(kind, "picture-") {
		l.servePicture(w, r, a, id, kind)
		return
	}
	if err != nil || a.MID == "" || r.Method != http.MethodGet || r.Header.Get("Sec-Fetch-Site") != "same-origin" ||
		!hmac.Equal([]byte(l.ticket(a, id)), []byte(r.PathValue("key"))) {
		http.Error(w, "作品访问已失效", http.StatusForbidden)
		return
	}
	db, err := l.open(ctx)
	if err != nil {
		http.Error(w, errStorage.Error(), 500)
		return
	}
	defer db.Close()
	check := func() error {
		current, err := l.session()
		if err != nil || a.Revision != current.Revision {
			return errChanged
		}
		return nil
	}
	if kind == "cover" {
		var art artwork
		at, err := l.cache(ctx, db, a.MID, "cover", id, &art, false)
		if err != nil || at == 0 || check() != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", art.MIME)
		_, _ = w.Write(art.Image)
		return
	}
	if kind != "video" || r.Header.Get("Sec-Fetch-Dest") != "video" {
		http.NotFound(w, r)
		return
	}
	var catalog []work
	if _, err := l.cache(ctx, db, a.MID, "works", "", &catalog, false); err != nil {
		http.Error(w, errStorage.Error(), 500)
		return
	}
	for _, item := range catalog {
		if item.ID == id {
			db.Close()
			l.play(w, r, a, item, check)
			return
		}
	}
	http.NotFound(w, r)
}

func (l *Library) play(w http.ResponseWriter, r *http.Request, a account, item work, check func() error) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Stop in-flight playback on sign-out, including from another window.
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if check() != nil {
					cancel()
					return
				}
			}
		}
	}()
	var urls []*url.URL
	err := l.refresh(ctx, a, func(get biliplatform.Get, _ map[string]any) error {
		view, err := get(ctx, "/x/web-interface/view", url.Values{"bvid": {item.ID}})
		if err != nil {
			return err
		}
		if str(view["bvid"]) != item.ID || str(view["aid"]) != item.AID || str(object(view["owner"])["mid"]) != a.MID {
			return errChanged
		}
		urls, err = biliplatform.VideoSources(ctx, get, item.ID, str(view["cid"]))
		return err
	})
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	// The API timeout must not truncate longer videos. Bound the header wait
	// separately and let the player cancel a stream on seek or close.
	client := &http.Client{Transport: l.client.Transport, CheckRedirect: l.client.CheckRedirect}
	if client.Transport == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ResponseHeaderTimeout = l.client.Timeout
		client.Transport = tr
		defer tr.CloseIdleConnections()
	}
	res, err := biliplatform.OpenVideo(ctx, client, urls, r.Header.Get("Range"), check)
	if err != nil {
		http.Error(w, "播放线路暂不可用", 502)
		return
	}
	defer res.Body.Close()
	if check() != nil {
		http.Error(w, errChanged.Error(), 409)
		return
	}
	biliplatform.StreamVideo(w, res)
}
