package station

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/douyincatalog"
)

type douyinCreatorWorksReadFunc = func(context.Context, string, stationbrowser.DouyinCreatorWorksRequest, func() error) (stationbrowser.DouyinCreatorWorksPage, error)

type douyinWorksGalleryKey struct {
	fish, owner, account, updated, work string
	revision                            uint64
}

type douyinWorksGallery struct {
	images, motion []string
	expires        time.Time
}

func (m *localDouyinWebLogin) worksGalleryRoutes(owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("GET /api/local/apps/douyin/works/gallery/{id}", owner.Protect(m.serveWorksGallery))
	mux.HandleFunc("GET /api/local/apps/douyin/works/gallery/{id}/{index}/{kind}", owner.Protect(m.serveWorksGallery))
}

func (m *localDouyinWebLogin) serveWorksGallery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	id := r.PathValue("id")
	if !douyinCatalogWorkID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 170*time.Second)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	identity, err := m.home.identity.Read()
	if err != nil || identity.LocalOwner == nil {
		websession.Fail(w, http.StatusForbidden, "本人图文作品当前不可读")
		return
	}
	catalog, record, err := m.readWorksCatalogView(ctx, identity.FishID, identity.LocalOwner.ID, true)
	if err != nil || catalog.AccountID == "" {
		websession.Fail(w, http.StatusForbidden, "请先连接抖音账号并同步本人作品")
		return
	}
	published := false
	for _, work := range catalog.Works {
		if work.ID == id && work.MediaType == "images" && work.publishedPublicly() {
			published = true
			break
		}
	}
	if !published {
		websession.Fail(w, http.StatusNotFound, "当前作品未核实为本人公开发布的图文")
		return
	}
	key := douyinWorksGalleryKey{identity.FishID, identity.LocalOwner.ID, catalog.AccountID, catalog.Coverage.UpdatedAt, id, record.Revision}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !m.worksCatalogStillAuthorized(key.fish, key.owner, record, key.account) {
			return apphost.ErrObservationForbidden
		}
		return nil
	}
	if err := check(); err != nil {
		websession.Fail(w, http.StatusForbidden, "图文预览授权已变化")
		return
	}
	m.mu.Lock()
	gallery := m.worksGalleries[key]
	read, downloadImage, downloadMotion := m.readWorks, m.readImages, m.readLivePhoto
	readNoteMotion := m.readNoteMotion
	m.mu.Unlock()

	if r.PathValue("kind") == "" {
		if !time.Now().Before(gallery.expires) {
			profile := filepath.Join(filepath.Dir(douyinWorksCatalogPath(m.home, key.fish)), record.Profile)
			gallery, err = readDouyinWorksGallery(ctx, profile, key, read, check)
			if err != nil {
				switch {
				case errors.Is(err, stationbrowser.ErrDouyinWebLoginRequired), errors.Is(err, stationbrowser.ErrDouyinLoginActive):
					websession.Respond(w, http.StatusConflict, map[string]string{"code": "douyin_video_login_required", "error": "请在抖音窗口完成登录或网页验证，再加载图片。"})
				case errors.Is(err, apphost.ErrObservationForbidden):
					websession.Fail(w, http.StatusForbidden, "图文预览授权已变化")
				case errors.Is(err, apphost.ErrObservationImagesSourceChanged), errors.Is(err, stationbrowser.ErrCreatorWorksAccountChanged):
					websession.Fail(w, http.StatusConflict, "创作者账号或作品已变化，请刷新作品列表后重试")
				default:
					websession.Fail(w, http.StatusBadGateway, "暂时无法读取图文原件，请重试或查看原作品")
				}
				return
			}
			if readNoteMotion != nil && (len(gallery.motion) != len(gallery.images) || slices.Contains(gallery.motion, "")) {
				// Creator Center may omit motion data even for a live photo.
				// The note reader verifies the same work and image count.
				sources, sourceErr := readNoteMotion(ctx, profile, id, len(gallery.images), check)
				if sourceErr == nil && len(sources) == len(gallery.images) {
					for i := range sources {
						if i < len(gallery.motion) && gallery.motion[i] != "" {
							sources[i] = gallery.motion[i]
						}
					}
					gallery.motion = sources
					gallery.expires = time.Now().Add(3 * time.Minute)
				}
				if check() != nil {
					websession.Fail(w, http.StatusForbidden, "图文预览授权已变化")
					return
				}
			}
			m.mu.Lock()
			if m.worksGalleries == nil {
				m.worksGalleries = make(map[douyinWorksGalleryKey]douyinWorksGallery)
			}
			for savedKey, saved := range m.worksGalleries {
				if time.Now().After(saved.expires) {
					delete(m.worksGalleries, savedKey)
				}
			}
			if len(m.worksGalleries) >= 32 {
				for savedKey := range m.worksGalleries {
					delete(m.worksGalleries, savedKey)
					break
				}
			}
			m.worksGalleries[key] = gallery
			m.mu.Unlock()
		}
		type photo struct {
			Image  string `json:"image"`
			Motion string `json:"motion,omitempty"`
		}
		items := make([]photo, len(gallery.images))
		for index := range gallery.images {
			prefix := "/api/local/apps/douyin/works/gallery/" + id + "/" + strconv.Itoa(index) + "/"
			items[index] = photo{Image: prefix + "image"}
			if index < len(gallery.motion) && gallery.motion[index] != "" {
				items[index].Motion = prefix + "motion"
			}
		}
		websession.Respond(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 || index >= len(gallery.images) || !time.Now().Before(gallery.expires) {
		http.NotFound(w, r)
		return
	}
	var media stationbrowser.DouyinWebMedia
	switch r.PathValue("kind") {
	case "image":
		if downloadImage == nil {
			err = apphost.ErrObservationImagesUnavailable
			break
		}
		var images []stationbrowser.DouyinWebMedia
		images, err = downloadImage(ctx, []string{gallery.images[index]}, check)
		if err == nil && len(images) == 1 {
			media = images[0]
		}
		if err == nil && (len(media.Data) == 0 || len(media.Data) > 2<<20 || http.DetectContentType(media.Data) != media.ContentType ||
			media.ContentType != "image/jpeg" && media.ContentType != "image/png" && media.ContentType != "image/webp" && media.ContentType != "image/gif") {
			err = apphost.ErrObservationImagesMedia
		}
	case "motion":
		if index >= len(gallery.motion) || gallery.motion[index] == "" || downloadMotion == nil {
			http.NotFound(w, r)
			return
		}
		media, err = downloadMotion(ctx, gallery.motion[index], check)
		if err == nil && (len(media.Data) > localDouyinMediaResponseLimit || !localDouyinMediaSignature(media.ContentType, media.Data)) {
			err = apphost.ErrObservationImagesMedia
		}
	default:
		http.NotFound(w, r)
		return
	}
	if denied := check(); denied != nil {
		websession.Fail(w, http.StatusForbidden, "图文预览授权已变化")
		return
	}
	if err != nil {
		websession.Fail(w, http.StatusBadGateway, "抖音暂未返回可播放的图文素材")
		return
	}
	w.Header().Set("Content-Type", media.ContentType)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(media.Data))
}

func readDouyinWorksGallery(ctx context.Context, profile string, key douyinWorksGalleryKey, read douyinCreatorWorksReadFunc, check func() error) (douyinWorksGallery, error) {
	if read == nil {
		return douyinWorksGallery{}, apphost.ErrObservationImagesUnavailable
	}
	seen := make(map[string]bool)
	for request := (stationbrowser.DouyinCreatorWorksRequest{}); ; request.Page++ {
		if err := check(); err != nil {
			return douyinWorksGallery{}, err
		}
		page, err := read(ctx, profile, request, check)
		if err != nil {
			return douyinWorksGallery{}, err
		}
		if err := check(); err != nil {
			return douyinWorksGallery{}, err
		}
		if page.Account != key.account || page.PageKey == "" || seen[page.PageKey] {
			return douyinWorksGallery{}, apphost.ErrObservationImagesSourceChanged
		}
		for _, work := range page.Works {
			if work.ID != key.work {
				continue
			}
			if !douyincatalog.HasImages(work) || work.ReviewStatus == "unknown" {
				return douyinWorksGallery{}, apphost.ErrObservationImagesSourceChanged
			}
			return douyinWorksGallery{work.Images, work.LivePhotos, time.Now().Add(3 * time.Minute)}, nil
		}
		if !page.CoverageKnown || !page.HasMore {
			return douyinWorksGallery{}, apphost.ErrObservationImagesSourceChanged
		}
		seen[page.PageKey] = true
		request.PreviousAccount, request.PreviousPageKey = page.Account, page.PageKey
	}
}
