package bilidesktop

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/workbench/publicationmedia"
	"wechat-bot/internal/workspacefs"
)

var publicationID = publicationmedia.ID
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
	item, e := publicationmedia.Import(ctx, l.publicationDir(a), name, body, size, false, func() error {
		if current, e := l.session(); e != nil || current.Revision != a.Revision {
			return errChanged
		}
		return nil
	}, func(item apphost.PublicationArtifact) (apphost.PublicationArtifact, error) {
		n := item.Bytes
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
	})
	if errors.Is(e, publicationmedia.ErrVideo) {
		return item, errMaterial
	}
	if errors.Is(e, publicationmedia.ErrStorage) {
		return item, errStorage
	}
	return item, e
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
	f, e := publicationmedia.Open(ctx, l.publicationDir(a), m, verify)
	if e != nil {
		return nil, errMaterial
	}
	return f, nil
}
