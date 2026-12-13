package bilidesktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

var publicationID = regexp.MustCompile("^work-[a-f0-9]{64}$")
var errMaterial = errors.New("请重新导入有效的 MP4 成片，或核对当前账号和文件完整性")

func (l *Library) publicationDir(a account) string {
	return filepath.Join(l.dir, "Publications", a.MID)
}

func (l *Library) previewURL(a account, id string) string {
	return MediaPath + l.ticket(a, "publication/"+id) + "/" + id + "/publication"
}

func (l *Library) previewPublication(w http.ResponseWriter, r *http.Request, a account, id string) {
	item, err := l.material(r.Context(), a, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	file, err := l.openMaterial(r.Context(), a, item, false)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "video/mp4")
	http.ServeContent(w, r, "video.mp4", time.Time{}, file)
}

// Only a user-selected byte stream enters the collection. The submitted
// filename is display metadata, never a path used to access the filesystem.
func (l *Library) importMaterial(ctx context.Context, a account, name string, body io.Reader, size int64) (apphost.PublicationArtifact, error) {
	var item apphost.PublicationArtifact
	if len(name) > 255 || strings.ContainsAny(name, "/\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 || !strings.EqualFold(filepath.Ext(name), ".mp4") || size < 12 {
		return item, errMaterial
	}
	dir := l.publicationDir(a)
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return item, errStorage
	}
	defer root.Close()
	temp := "import-" + rand.Text() + ".tmp"
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return item, errStorage
	}
	defer root.Remove(temp)
	defer f.Close()
	head := make([]byte, 12)
	if _, err = io.ReadFull(body, head); err != nil || string(head[4:8]) != "ftyp" {
		return item, errMaterial
	}
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, digest), io.MultiReader(bytes.NewReader(head), body))
	if err != nil || n != size || f.Sync() != nil || f.Close() != nil || ctx.Err() != nil {
		return item, errStorage
	}
	sha := hex.EncodeToString(digest.Sum(nil))
	item = apphost.PublicationArtifact{ID: "work-" + sha, Name: name, SHA256: sha, Bytes: n}
	release, err := hostfile.TryLock(filepath.Join(dir, "import.lock"))
	if err != nil {
		return item, errors.New("另一窗口正在保存视频，请稍后重试")
	}
	defer release()
	if current, err := l.session(); err != nil || current.Revision != a.Revision {
		return item, errChanged
	}
	target := item.ID + ".mp4"
	if _, err = root.Lstat(target); err == nil {
		file, e := l.openMaterial(ctx, a, item, true)
		if e != nil {
			return item, e
		}
		file.Close()
	} else if !errors.Is(err, os.ErrNotExist) || root.Rename(temp, target) != nil {
		return item, errStorage
	}
	db, err := l.open(ctx)
	if err != nil {
		return item, err
	}
	defer db.Close()
	var previous apphost.PublicationArtifact
	at, err := l.cache(ctx, db, a.MID, "material", item.ID, &previous, false)
	if err != nil {
		return item, err
	}
	if at != 0 && previous.ID == item.ID && previous.SHA256 == item.SHA256 && previous.Bytes == n {
		return previous, nil
	}
	_, err = l.cache(ctx, db, a.MID, "material", item.ID, &item, true)
	return item, err
}

func (l *Library) material(ctx context.Context, a account, id string) (apphost.PublicationArtifact, error) {
	var item apphost.PublicationArtifact
	if !publicationID.MatchString(id) {
		return item, errMaterial
	}
	db, err := l.open(ctx)
	if err != nil {
		return item, err
	}
	defer db.Close()
	at, err := l.cache(ctx, db, a.MID, "material", id, &item, false)
	if err != nil || at == 0 || item.ID != id || "work-"+item.SHA256 != id || item.Bytes < 12 {
		return item, errMaterial
	}
	return item, nil
}

func (l *Library) materials(ctx context.Context, a account) (any, error) {
	root, err := workspacefs.EnsurePath(l.publicationDir(a))
	if err != nil {
		return nil, errStorage
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, errStorage
	}
	var items []map[string]any
	db, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".mp4")
		if !ok || !publicationID.MatchString(id) || !entry.Type().IsRegular() {
			continue
		}
		var m apphost.PublicationArtifact
		at, err := l.cache(ctx, db, a.MID, "material", id, &m, false)
		if err != nil {
			return nil, err
		}
		if at != 0 && m.ID == id && "work-"+m.SHA256 == id {
			items = append(items, map[string]any{"source": "snapshot", "id": "artifact-" + id, "name": m.Name, "display_title": m.Name + " · " + m.SHA256[:8], "preview_url": l.previewURL(a, id)})
		}
	}
	return map[string]any{"items": items}, nil
}

func (l *Library) openMaterial(ctx context.Context, a account, m apphost.PublicationArtifact, verify bool) (*os.File, error) {
	if !publicationID.MatchString(m.ID) || m.ID != "work-"+m.SHA256 {
		return nil, errMaterial
	}
	root, err := workspacefs.OpenPath(l.publicationDir(a))
	if err != nil {
		return nil, errStorage
	}
	defer root.Close()
	f, err := workspacefs.OpenRegular(root, m.ID+".mp4")
	if err != nil {
		return nil, errMaterial
	}
	st, err := f.Stat()
	if err != nil || st.Size() != m.Bytes {
		f.Close()
		return nil, errMaterial
	}
	if verify {
		h := sha256.New()
		if _, err = io.Copy(h, f); err != nil || hex.EncodeToString(h.Sum(nil)) != m.SHA256 || ctx.Err() != nil {
			f.Close()
			return nil, errMaterial
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			f.Close()
			return nil, errStorage
		}
	}
	return f, nil
}
