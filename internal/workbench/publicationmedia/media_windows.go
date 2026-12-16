// Package publicationmedia stores owner-selected videos by digest. Display
// names never determine filesystem paths. The caller owns account isolation.
package publicationmedia

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

var ID = regexp.MustCompile("^work-[a-f0-9]{64}$")
var ErrVideo = errors.New("成片格式、长度或摘要无效，请重新导入")
var ErrStorage = errors.New("无法保存或读取本机成片")

func extension(name string) string { return strings.ToLower(filepath.Ext(name)) }

// Import retains the material lock until the caller saves its metadata.
func Import(ctx context.Context, dir, name string, body io.Reader, size int64, webm bool, guard func() error, commit func(apphost.PublicationArtifact) (apphost.PublicationArtifact, error)) (apphost.PublicationArtifact, error) {
	var item apphost.PublicationArtifact
	ext := extension(name)
	if len(name) > 255 || strings.ContainsAny(name, "/\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 || ext != ".mp4" && (!webm || ext != ".webm") || size < 12 {
		return item, ErrVideo
	}
	root, e := workspacefs.EnsurePath(dir)
	if e != nil {
		return item, ErrStorage
	}
	defer root.Close()
	temp := "import-" + rand.Text() + ".tmp"
	f, e := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return item, ErrStorage
	}
	defer root.Remove(temp)
	defer f.Close()
	head := make([]byte, 12)
	if ext == ".webm" {
		head = make([]byte, min(size, 4096))
	}
	if _, e = io.ReadFull(body, head); e != nil || ext == ".mp4" && string(head[4:8]) != "ftyp" || ext == ".webm" && (!bytes.HasPrefix(head, []byte{0x1a, 0x45, 0xdf, 0xa3}) || !bytes.Contains(head, []byte("webm"))) {
		return item, ErrVideo
	}
	hash := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, hash), io.MultiReader(bytes.NewReader(head), body))
	if e != nil || n != size || f.Sync() != nil || f.Close() != nil || ctx.Err() != nil {
		return item, ErrStorage
	}
	sha := hex.EncodeToString(hash.Sum(nil))
	item = apphost.PublicationArtifact{ID: "work-" + sha, Name: name, SHA256: sha, Bytes: n}
	release, e := hostfile.TryLock(filepath.Join(dir, "import.lock"))
	if e != nil {
		return item, ErrStorage
	}
	defer release()
	if e := guard(); e != nil {
		return item, e
	}
	target := item.ID + ext
	if _, e := root.Lstat(target); e == nil {
		file, e := Open(ctx, dir, item, true)
		if e != nil {
			return item, e
		}
		file.Close()
	} else if !errors.Is(e, os.ErrNotExist) || root.Rename(temp, target) != nil {
		return item, ErrStorage
	}
	return commit(item)
}

func Open(ctx context.Context, dir string, m apphost.PublicationArtifact, verify bool) (*os.File, error) {
	ext := extension(m.Name)
	if !ID.MatchString(m.ID) || m.ID != "work-"+m.SHA256 || ext != ".mp4" && ext != ".webm" {
		return nil, ErrVideo
	}
	root, e := workspacefs.OpenPath(dir)
	if e != nil {
		return nil, ErrStorage
	}
	defer root.Close()
	f, e := workspacefs.OpenRegular(root, m.ID+ext)
	if e != nil {
		return nil, ErrVideo
	}
	st, e := f.Stat()
	if e != nil || st.Size() != m.Bytes {
		f.Close()
		return nil, ErrVideo
	}
	if verify {
		h := sha256.New()
		if _, e = io.Copy(h, f); e != nil || hex.EncodeToString(h.Sum(nil)) != m.SHA256 || ctx.Err() != nil {
			f.Close()
			return nil, ErrVideo
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			f.Close()
			return nil, ErrStorage
		}
	}
	return f, nil
}
