package bilidesktop

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/biliplatform"
)

func pictureContent(r map[string]any) map[string]any { return object(r["content"]) }

func (l *Library) storePicture(ctx context.Context, db *sql.DB, a account, work, source string) string {
	u, e := biliplatform.CoverURL(source)
	if e != nil {
		return ""
	}
	mime, data, e := biliplatform.ReadImage(ctx, l.client, u, "comment-image")
	if e != nil || len(data) == 0 || http.DetectContentType(data) != mime {
		return ""
	}
	key := fmt.Sprintf("%x", sha256.Sum256(data))
	_, e = l.cache(ctx, db, a.MID, "comment-image", work+"-"+key, artwork{MIME: mime, Image: data}, true)
	if e != nil {
		return ""
	}
	return key
}

// Images are fetched without the account cookie, only during an explicit or
// authorized sync. A new snapshot never overwrites an earlier image's bytes.
func (l *Library) syncPictures(ctx context.Context, db *sql.DB, a account, work string, snap bilibili.Snapshot) int {
	seen := map[string]string{}
	missing := 0
	fetch := func(source string) string {
		if key, ok := seen[source]; ok {
			return key
		}
		seen[source] = ""
		key := l.storePicture(ctx, db, a, work, source)
		seen[source] = key
		return key
	}
	visit := func(row map[string]any) {
		c := pictureContent(row)
		if c["invalid_image"] == true {
			missing++
		}
		sources := str(c["image_sources"])
		if sources == "" {
			return
		}
		var keys []string
		for _, src := range strings.Split(sources, "\n") {
			key := fetch(src)
			if key == "" {
				missing++
				c["missing_image"] = true
				continue
			}
			keys = append(keys, key)
		}
		c["image_keys"] = strings.Join(keys, "\n")
	}
	for _, row := range snap.Roots {
		visit(row)
		for _, child := range snap.Threads[id(row, "rpid")] {
			visit(child)
		}
	}
	return missing
}

func (l *Library) pictureLinks(a account, work string, checked int64, c map[string]any) []string {
	var urls []string
	for _, key := range strings.Fields(str(c["image_keys"])) {
		kind := fmt.Sprintf("picture-%d-%s", checked, key)
		urls = append(urls, MediaPath+l.ticket(a, work+"/"+kind)+"/"+work+"/"+kind)
	}
	return urls
}

// Other open threads still display local images signed for the previous revision.
func (l *Library) renewPictures(a account, work string, checked int64, snap bilibili.Snapshot, root string) map[string][]string {
	links := map[string][]string{}
	add := func(r map[string]any) {
		rid := id(r, "rpid")
		if urls := l.pictureLinks(a, work, checked, pictureContent(r)); len(urls) > 0 && !snap.Deleted[rid] {
			links[rid] = urls
		}
	}
	for _, r := range snap.Roots {
		rid := id(r, "rpid")
		if rid == root || snap.Deleted[rid] {
			continue
		}
		add(r)
		for _, child := range snap.Threads[rid] {
			add(child)
		}
	}
	return links
}

func (l *Library) pictureURLs(a account, work string, checked int64, page map[string]any) {
	mapRow := func(row map[string]any) {
		c := pictureContent(row)
		if c == nil {
			return
		}
		urls := l.pictureLinks(a, work, checked, c)
		delete(c, "image_sources")
		delete(c, "image_keys")
		c["image_urls"] = urls
		c["picture_checked"] = checked
	}
	root := object(page["root"])
	rootContent := pictureContent(root)
	attached := rootContent["image_sources"] != nil || rootContent["invalid_image"] == true
	mapRow(root)
	rows, _ := page["replies"].([]map[string]any)
	for _, r := range rows {
		if attached {
			pictureContent(r)["root_image"] = true
		}
		mapRow(r)
	}
}

func (l *Library) picture(ctx context.Context, db *sql.DB, a account, id, key string) (artwork, error) {
	var art artwork
	at, e := l.cache(ctx, db, a.MID, "comment-image", id+"-"+key, &art, false)
	if e != nil || at == 0 || fmt.Sprintf("%x", sha256.Sum256(art.Image)) != key || art.MIME != http.DetectContentType(art.Image) {
		return artwork{}, errors.New("评论附件不可用，请刷新评论")
	}
	return art, nil
}

func (l *Library) servePicture(w http.ResponseWriter, r *http.Request, a account, id, kind string) {
	if !hmac.Equal([]byte(l.ticket(a, id+"/"+kind)), []byte(r.PathValue("key"))) {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	db, err := l.open(ctx)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer db.Close()
	var checked int64
	scope := "comments"
	if strings.HasPrefix(id, "post-") {
		scope = "dynamic-detail"
	}
	if err = db.QueryRowContext(ctx, `SELECT checked FROM creator_browse WHERE scope=? AND kind=? AND work=? AND page=''`, a.MID, scope, id).Scan(&checked); err != nil {
		http.NotFound(w, r)
		return
	}
	key, ok := strings.CutPrefix(kind, fmt.Sprintf("picture-%d-", checked))
	if !ok || len(key) != 64 {
		http.NotFound(w, r)
		return
	}
	art, err := l.picture(ctx, db, a, id, key)
	if err != nil || !l.CurrentLogin(a.MID, a.Revision) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", art.MIME)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(art.Image)
}
