package douyindesktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	sb "wechat-bot/internal/stationbrowser"
)

type mediaBrowser struct {
	images func(context.Context, []string, func() error) ([]sb.DouyinWebMedia, error)
	video  func(context.Context, string, string, func() error) (sb.DouyinWebMedia, error)
	live   func(context.Context, string, string, int, func() error) ([]string, error)
	motion func(context.Context, string, func() error) (sb.DouyinWebMedia, error)
}

var errPreviewBusy = errors.New("正在读取其他作品，请稍后重试")

func validPhoto(m sb.DouyinWebMedia) bool {
	switch m.ContentType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return len(m.Data) <= 2<<20 && http.DetectContentType(m.Data) == m.ContentType
	}
	return false
}
func validMovie(m sb.DouyinWebMedia) bool {
	if len(m.Data) > 32<<20 {
		return false
	}
	switch m.ContentType {
	case "video/mp4":
		return len(m.Data) >= 12 && string(m.Data[4:8]) == "ftyp"
	case "video/webm":
		return len(m.Data) >= 4 && bytes.Equal(m.Data[:4], []byte{0x1a, 0x45, 0xdf, 0xa3})
	}
	return false
}
func (b mediaBrowser) photo(ctx context.Context, src string) (sb.DouyinWebMedia, error) {
	if b.images != nil && ctx.Err() == nil {
		items, e := b.images(ctx, []string{src}, ctx.Err)
		if e == nil && len(items) == 1 && validPhoto(items[0]) {
			return items[0], ctx.Err()
		}
	}
	return sb.DouyinWebMedia{}, errPage
}
func coverName(account, id string) string { return "cover-" + cacheName(account+"/"+id) }

// Use only freshly observed thumbnails. The catalog and cover files contain
// no CDN locations. A failed cover never invalidates a successful works sync.
func (l *Library) syncCovers(ctx context.Context, page sb.DouyinCreatorWorksPage) {
	if l.web.images == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var workers sync.WaitGroup
	slots := make(chan struct{}, 3)
	for _, row := range page.Works {
		if row.Visibility != "公开" || row.Reviewing || row.ReviewStatus != "not_reviewing" || !numeric.MatchString(row.ID) || len(row.CoverURLs) == 0 {
			continue
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			task, stop := context.WithTimeout(ctx, 8*time.Second)
			defer stop()
			for _, src := range row.CoverURLs {
				if task.Err() != nil {
					return
				}
				if m, e := l.web.photo(task, src); e == nil {
					_ = l.save(coverName(page.Account, row.ID), m)
					return
				}
			}
		}()
	}
	workers.Wait()
}

const mediaRoute = "/api/local/media/douyin/"

type mediaRow struct {
	work
	Base  string `json:"media_path"`
	Cover bool   `json:"has_cover"`
}
type gallery struct {
	version        string
	images, motion []string
	expires        time.Time
}
type previewSession struct {
	owner, profile string
	catalog        catalog
	mu             sync.Mutex
	ctx            context.Context
	stop           context.CancelFunc
	rows           map[string]mediaRow
	galleries      map[string]gallery
	// Keep one recent movie for the browser's subsequent range requests.
	moviePath string
	movie     sb.DouyinWebMedia
	expires   time.Time
}

func (l *Library) retirePreview() {
	if l.preview != nil {
		l.preview.stop()
		l.preview = nil
	}
}
func (l *Library) previewRows(c catalog) []mediaRow {
	if l.preview == nil {
		ctx, stop := context.WithCancel(l.life)
		l.preview = &previewSession{owner: l.session.Account, profile: l.profilePath(l.session.Profile), catalog: c, ctx: ctx, stop: stop, rows: make(map[string]mediaRow), galleries: make(map[string]gallery)}
	}
	rows := make([]mediaRow, 0, len(c.Works))
	for _, item := range c.Works {
		row, ok := l.preview.rows[item.ID]
		if !ok {
			st, e := l.root.Lstat(coverName(l.session.Account, item.ID))
			row = mediaRow{item, mediaRoute + rand.Text() + "/" + item.ID, e == nil && st.Mode().IsRegular()}
			l.preview.rows[item.ID] = row
		}
		rows = append(rows, row)
	}
	return rows
}
func (l *Library) RegisterMedia(mux *http.ServeMux) {
	const prefix = mediaRoute + "{key}/{id}/"
	mux.HandleFunc("GET "+prefix+"{kind}", l.media)
	mux.HandleFunc("POST "+prefix+"gallery", l.media)
	mux.HandleFunc("GET "+prefix+"gallery/{version}/{index}/{kind}", l.media)
}

// Access is tied to a single process, verified login, catalog and work.
// A media element cannot send the POST header, so GET also requires an
// unguessable path from the authenticated catalog and a same-origin load.
func (l *Library) media(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	l.mu.Lock()
	p := l.preview
	id := r.PathValue("id")
	if p == nil || p.ctx.Err() != nil || l.session.Account == "" || l.win != nil ||
		p.rows[id].Base != mediaRoute+r.PathValue("key")+"/"+id {
		l.mu.Unlock()
		http.Error(w, "作品访问已失效", 403)
		return
	}
	row := p.rows[id]
	l.mu.Unlock()
	task, cancel := context.WithTimeout(r.Context(), 170*time.Second)
	defer cancel()
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	if r.Method == http.MethodPost {
		l.loadGallery(task, w, p, row)
		return
	}
	kind := r.PathValue("kind")
	movie := kind == "video" || kind == "motion"
	dest := r.Header.Get("Sec-Fetch-Dest")
	if r.Method != http.MethodGet || r.Header.Get("Sec-Fetch-Site") != "same-origin" || movie && dest != "video" || !movie && dest != "image" {
		http.Error(w, "作品访问已失效", 403)
		return
	}
	m, e := l.readMedia(task, p, row, r)
	if e != nil || p.ctx.Err() != nil || task.Err() != nil || movie && !validMovie(m) || !movie && !validPhoto(m) {
		http.Error(w, "无法加载作品，请重新同步或查看原作品", http.StatusBadGateway)
		return
	}
	if version := r.PathValue("version"); version != "" {
		p.mu.Lock()
		current := p.galleries[id]
		p.mu.Unlock()
		if version != current.version || !time.Now().Before(current.expires) {
			http.Error(w, "请重新加载图文", http.StatusGone)
			return
		}
	}
	w.Header().Set("Content-Type", m.ContentType)
	http.ServeContent(w, r, "", time.Time{}, guardedMedia{bytes.NewReader(m.Data), p.ctx})
}

type guardedMedia struct {
	io.ReadSeeker
	ctx context.Context
}

func (g guardedMedia) Read(b []byte) (int, error) {
	if e := g.ctx.Err(); e != nil {
		return 0, e
	}
	return g.ReadSeeker.Read(b)
}

// Recheck the creator, publication, kind and exact page before a live read.
func (l *Library) source(ctx context.Context, p *previewSession, row mediaRow) (string, sb.DouyinCreatorWork, error) {
	if p.ctx.Err() != nil {
		return "", sb.DouyinCreatorWork{}, errPage
	}
	return l.verifyWork(ctx, p.catalog, p.owner, p.profile, row.work)
}

func (l *Library) verifyWork(ctx context.Context, c catalog, owner, profile string, row work) (string, sb.DouyinCreatorWork, error) {
	if ctx.Err() != nil || row.Page < 0 || row.Page >= len(c.Keys) {
		return "", sb.DouyinCreatorWork{}, errPage
	}
	page, e := l.web.works(ctx, profile, c.request(owner, row.Page), ctx.Err)
	if e != nil {
		return "", sb.DouyinCreatorWork{}, e
	}
	if page.Account != owner || page.PageKey != c.Keys[row.Page] || ctx.Err() != nil {
		return "", sb.DouyinCreatorWork{}, errSession
	}
	for _, v := range page.Works {
		if v.ID == row.ID && v.Visibility == "公开" && !v.Reviewing && v.ReviewStatus == "not_reviewing" &&
			(row.Kind == "video" && v.Video || row.Kind == "images" && !v.Video && len(v.Images) > 0) {
			return profile, v, nil
		}
	}
	return "", sb.DouyinCreatorWork{}, errPage
}

func (l *Library) loadGallery(ctx context.Context, w http.ResponseWriter, p *previewSession, row mediaRow) {
	if row.Kind != "images" {
		http.Error(w, "请选择图文作品", 400)
		return
	}
	if !l.profileUse.TryLock() {
		http.Error(w, errPreviewBusy.Error(), 409)
		return
	}
	defer l.profileUse.Unlock()
	profile, src, e := l.source(ctx, p, row)
	if e != nil {
		if errors.Is(e, sb.ErrDouyinWebLoginRequired) {
			http.Error(w, "请在账号与授权完成网页验证，再重新加载图文", 409)
			return
		}
		http.Error(w, "无法确认图文归属，请重新同步作品", 409)
		return
	}
	count := len(src.Images)
	motion := make([]string, count)
	if len(src.LivePhotos) == count {
		copy(motion, src.LivePhotos)
	}
	if slices.Contains(motion, "") && l.web.live != nil {
		extra, err := l.web.live(ctx, profile, row.ID, count, ctx.Err)
		if err == nil && len(extra) == count {
			for i := range extra {
				if motion[i] == "" {
					motion[i] = extra[i]
				}
			}
		}
	}
	if ctx.Err() != nil || p.ctx.Err() != nil {
		http.Error(w, "授权已变化", 403)
		return
	}
	g := gallery{rand.Text(), src.Images, motion, time.Now().Add(3 * time.Minute)}
	p.mu.Lock()
	for key, old := range p.galleries {
		if time.Now().After(old.expires) {
			delete(p.galleries, key)
		}
	}
	p.galleries[row.ID] = g
	p.mu.Unlock()
	type entry struct {
		Image  string `json:"image"`
		Motion string `json:"motion,omitempty"`
	}
	items := make([]entry, count)
	for i := range items {
		path := row.Base + "/gallery/" + g.version + "/" + strconv.Itoa(i) + "/"
		items[i].Image = path + "image"
		if motion[i] != "" {
			items[i].Motion = path + "motion"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"version": g.version, "items": items})
}

func (l *Library) readMedia(ctx context.Context, p *previewSession, row mediaRow, r *http.Request) (sb.DouyinWebMedia, error) {
	var empty sb.DouyinWebMedia
	kind := r.PathValue("kind")
	version := r.PathValue("version")
	if kind == "cover" && version == "" && row.Cover {
		var cover sb.DouyinWebMedia
		l.mu.Lock()
		defer l.mu.Unlock()
		if p.ctx.Err() != nil {
			return empty, errSession
		}
		err := l.read(coverName(p.owner, row.ID), &cover)
		return cover, err
	}
	p.mu.Lock()
	g := p.galleries[row.ID]
	if p.moviePath == r.URL.Path && (version == "" || version == g.version) && time.Now().Before(p.expires) {
		m := p.movie
		p.mu.Unlock()
		return m, nil
	}
	p.mu.Unlock()
	var m sb.DouyinWebMedia
	var err error
	expiry := time.Now().Add(3 * time.Minute)
	switch {
	case row.Kind == "video" && kind == "video" && version == "":
		if !l.profileUse.TryLock() {
			return empty, errPreviewBusy
		}
		defer l.profileUse.Unlock()
		profile, _, e := l.source(ctx, p, row)
		if e != nil {
			return empty, e
		}
		m, err = l.web.video(ctx, profile, row.ID, ctx.Err)
	case row.Kind == "images" && version != "" && version == g.version && time.Now().Before(g.expires):
		i, e := strconv.Atoi(r.PathValue("index"))
		if e != nil || i < 0 || i >= len(g.images) {
			return empty, errPage
		}
		if kind == "image" {
			return l.web.photo(ctx, g.images[i])
		}
		if kind != "motion" || g.motion[i] == "" {
			return empty, errPage
		}
		expiry = g.expires
		m, err = l.web.motion(ctx, g.motion[i], ctx.Err)
	default:
		return empty, errPage
	}
	if err != nil {
		return empty, err
	}
	if !validMovie(m) || ctx.Err() != nil || p.ctx.Err() != nil {
		return empty, errPage
	}
	p.mu.Lock()
	if version != "" && p.galleries[row.ID].version != version {
		p.mu.Unlock()
		return empty, errPage
	}
	p.moviePath, p.movie, p.expires = r.URL.Path, m, expiry
	p.mu.Unlock()
	return m, nil
}
