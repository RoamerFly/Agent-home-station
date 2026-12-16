package station

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workspacefs"
)

const biliWorkNoteLimit = 4000

type biliWorkNote struct {
	Note string `json:"note"`
}

func validBiliWorkNote(note string) bool {
	return utf8.ValidString(note) && !strings.ContainsRune(note, 0) && utf8.RuneCountInString(note) <= biliWorkNoteLimit
}

func readBiliWorkNote(data string, a creatorPlatformAccount, id string) (string, error) {
	path := filepath.Join(filepath.Dir(creatorWorkContextPath(data, a, id)), id+".owner-note.md")
	root, err := workspacefs.OpenPath(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := workspacefs.OpenRegular(root, filepath.Base(path))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, 4*biliWorkNoteLimit+1))
	if err != nil {
		return "", err
	}
	if !validBiliWorkNote(string(body)) {
		return "", errors.New("号主备注内容无效")
	}
	return string(body), nil
}

func writeBiliWorkNote(data string, a creatorPlatformAccount, id, note string) error {
	path := filepath.Join(filepath.Dir(creatorWorkContextPath(data, a, id)), id+".owner-note.md")
	root, err := workspacefs.EnsurePath(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(filepath.Base(path)); err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("号主备注保存位置无效")
	}
	return hostfile.WritePrivate(path, []byte(note))
}

func (b *biliWorkbench) workNote(w http.ResponseWriter, r *http.Request, home *localHomeService) {
	creatorWorkNote(w, r, home, "bilibili", func(ctx context.Context, id string) (creatorPlatformAccount, error) {
		if r.Method == http.MethodGet {
			return b.localBrowseAccount(home)
		}
		a, err := b.interestAccount(ctx, home)
		if err == nil && !biliInteger.MatchString(b.catalogWork(a.Cookie, a.ID, id).aid) {
			_, err = b.ownedContent(ctx, biliWorkbenchInput{Kind: "video", BVID: id}, a.Cookie, a.ID)
		}
		if err == nil && !b.interestAccountCurrent(home, a) {
			err = errors.New("B 站账号已变化")
		}
		return a, err
	})
}

func creatorWorkNote(w http.ResponseWriter, r *http.Request, home *localHomeService, app string,
	verify func(context.Context, string) (creatorPlatformAccount, error)) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	if !validCreatorWorkID(app, id) {
		websession.Fail(w, http.StatusBadRequest, "请选择一个本人作品")
		return
	}
	var note biliWorkNote
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if !websession.Decode(w, r, &note) {
			return
		}
		note.Note = strings.TrimSpace(note.Note)
		if !validBiliWorkNote(note.Note) {
			websession.Fail(w, http.StatusBadRequest, "号主备注最多 4000 字")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	a, err := verify(ctx, id)
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	if r.Method == http.MethodPost {
		err = writeBiliWorkNote(home.dataDir, a, id, note.Note)
	} else {
		note.Note, err = readBiliWorkNote(home.dataDir, a, id)
	}
	if err != nil {
		websession.Fail(w, http.StatusInternalServerError, "号主备注暂不可读写")
		return
	}
	websession.Respond(w, http.StatusOK, note)
}
