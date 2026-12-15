package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"wechat-bot/internal/identity"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workspacefs"
)

// Source and title are optional hints outside record.json. Neither changes the
// immutable bytes or the ID of an existing registered work.
type localArtifactSource struct {
	RelativePath string `json:"relative_path"`
}

type localArtifactTitle struct {
	Title string `json:"title"`
}

func validArtifactTitle(title string) bool {
	if title == "" || title != strings.TrimSpace(title) || utf8.RuneCountInString(title) > 120 {
		return false
	}
	for _, r := range title {
		if unicode.IsControl(r) || strings.ContainsRune("\\/:*?\"<>|", r) {
			return false
		}
	}
	return strings.TrimRight(title, " .") == title
}

func defaultArtifactTitle(a localArtifact, recordedAt time.Time) string {
	stem := strings.TrimSuffix(a.Name, filepath.Ext(a.Name))
	switch strings.ToLower(strings.TrimSpace(stem)) {
	case "", "original", "output", "result", "comfy-image", "comfy-video", "image", "video", "document":
		kind := "成品"
		switch ext := strings.ToLower(filepath.Ext(a.Name)); ext {
		case ".mp4", ".mov", ".webm", ".mkv":
			kind = "视频作品"
		case ".png", ".jpg", ".jpeg", ".webp", ".gif":
			kind = "图片作品"
		case ".mp3", ".wav", ".flac", ".m4a":
			kind = "音频作品"
		case ".pdf", ".docx", ".txt", ".md":
			kind = "文档作品"
		}
		return recordedAt.Local().Format("2006-01-02") + " " + kind + " " + strings.TrimPrefix(a.ID, "work-")[:8]
	default:
		if validArtifactTitle(stem) {
			return stem
		}
		return recordedAt.Local().Format("2006-01-02") + " 成品 " + strings.TrimPrefix(a.ID, "work-")[:8]
	}
}

func (s *localArtifactStore) artifactRecordInfo(a localArtifact) (os.FileInfo, error) {
	root, err := workspacefs.OpenPath(filepath.Join(s.home.dataDir, "artifacts", a.ID))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Stat("record.json")
}

func (s *localArtifactStore) artifactDisplayTitle(a localArtifact, recordedAt time.Time) string {
	root, err := workspacefs.OpenPath(filepath.Join(s.home.dataDir, "artifacts", "标题"))
	if err == nil {
		defer root.Close()
		file, e := workspacefs.OpenRegular(root, a.ID+".json")
		if e == nil {
			defer file.Close()
			var title localArtifactTitle
			raw, e := io.ReadAll(io.LimitReader(file, 1025))
			if e == nil && len(raw) <= 1024 && json.Unmarshal(raw, &title) == nil && validArtifactTitle(title.Title) {
				return title.Title
			}
		}
	}
	return defaultArtifactTitle(a, recordedAt)
}

func (s *localArtifactStore) artifactWorkItem(a localArtifact, info os.FileInfo) localWorkItem {
	id := "artifact-" + a.ID
	mimeType, preview := workMIME(a.Name)
	item := localWorkItem{ID: id, Application: "home", Category: "works", Name: a.Name,
		DisplayTitle: s.artifactDisplayTitle(a, info.ModTime()), Path: "已登记成品/" + a.Name,
		Source: "snapshot", Bytes: a.Bytes, ModifiedAt: info.ModTime().UTC().Format("2006-01-02T15:04:05.000000000Z"),
		MIME: mimeType, Previewable: preview, DownloadURL: "/api/local/works/" + id + "/download", CanReveal: true}
	if preview {
		item.PreviewURL = "/api/local/works/" + id + "/preview"
	}
	return item
}

func (s *localArtifactStore) getWork(w http.ResponseWriter, r *http.Request) {
	ref, ok := parseWorkID(r.PathValue("id"))
	if !ok || ref.kind == "trash" {
		websession.Fail(w, 404, "作品不存在")
		return
	}
	var item localWorkItem
	if ref.kind == "artifact" {
		a, err := s.read(ref.rel)
		if err != nil {
			websession.Fail(w, 404, "作品不可读取")
			return
		}
		file, err := s.open(r.Context(), a, func() bool { _, allowed := s.access(a); return allowed })
		if err != nil {
			websession.Fail(w, 404, "作品不可读取")
			return
		}
		file.Close()
		info, err := s.artifactRecordInfo(a)
		if err != nil {
			websession.Fail(w, 404, "作品不可读取")
			return
		}
		item = s.artifactWorkItem(a, info)
	} else {
		grant, err := (&localWorkspaceAccess{home: s.home}).resolve()
		if err != nil {
			websession.Fail(w, 403, "家目录授权不可用")
			return
		}
		file, info, err := s.workFile(ref, grant)
		if err != nil {
			websession.Fail(w, 404, "作品不可读取")
			return
		}
		file.Close()
		item = workFileItem(ref.app, ref.rel, info)
	}
	w.Header().Set("Cache-Control", "no-store")
	websession.Respond(w, 200, map[string]any{"item": item})
}

func (s *localArtifactStore) putArtifactTitle(w http.ResponseWriter, r *http.Request) {
	ref, ok := parseWorkID(r.PathValue("id"))
	if !ok || ref.kind != "artifact" {
		websession.Fail(w, 404, "已登记作品不存在")
		return
	}
	var input localArtifactTitle
	if !websession.Decode(w, r, &input) {
		return
	}
	if !validArtifactTitle(input.Title) {
		websession.Fail(w, 400, "标题须为 1 至 120 字，不能包含路径符号、控制字符或末尾空格、句点")
		return
	}
	a, err := s.read(ref.rel)
	if err != nil {
		websession.Fail(w, 404, "已登记作品不存在或来源已变化")
		return
	}
	access := &localWorkspaceAccess{home: s.home}
	grant, err := access.resolve()
	if err != nil {
		websession.Fail(w, 403, "家目录授权不可用")
		return
	}
	s.worksMu.Lock()
	defer s.worksMu.Unlock()
	infoBefore, err := s.artifactRecordInfo(a)
	if err != nil {
		websession.Fail(w, 404, "已登记作品不存在")
		return
	}
	oldTitle := s.artifactDisplayTitle(a, infoBefore.ModTime())
	err = access.withCurrentWriteGrant(grant, func() error {
		root, err := workspacefs.EnsurePath(filepath.Join(s.home.dataDir, "artifacts", "标题"))
		if err != nil {
			return err
		}
		defer root.Close()
		stage := ".title-" + identity.RandomToken()
		defer root.Remove(stage)
		if err := writeLegacyStagedFile(root, stage, input); err != nil {
			return err
		}
		return root.Rename(stage, a.ID+".json")
	})
	if err != nil {
		websession.Fail(w, 409, "保存标题失败："+err.Error())
		return
	}
	info, err := s.artifactRecordInfo(a)
	if err != nil {
		websession.Fail(w, 503, "标题已保存，读取作品时出错")
		return
	}
	if oldTitle != input.Title {
		// Only pristine generated copies are removed; edited copies remain.
		s.cleanupArtifactPresentations(r.Context(), a, info.ModTime(), oldTitle)
	}
	w.Header().Set("Cache-Control", "no-store")
	websession.Respond(w, 200, map[string]any{"item": s.artifactWorkItem(a, info)})
}

func artifactPresentationFilename(a localArtifact, title string) string {
	ext := strings.ToLower(filepath.Ext(a.Name))
	if ext == "" || len(ext) > 12 {
		ext = ".bin"
	}
	// Windows limits one name to 255 UTF-16 code units. A short title also
	// keeps Explorer's list readable when several works share a folder.
	runes := []rune(title)
	if len(runes) > 64 {
		runes = runes[:64]
	}
	stem := strings.TrimRight(string(runes), " .")
	if stem == "" {
		stem = "成品"
	}
	shortID := strings.TrimPrefix(a.ID, "work-")[:8]
	if strings.HasSuffix(stem, " "+shortID) || strings.HasSuffix(stem, "-"+shortID) {
		return stem + ext
	}
	return stem + "-" + shortID + ext
}

func artifactFileMatches(ctx context.Context, file *os.File, a localArtifact) bool {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.Bytes {
		return false
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(attachmentGrantWriter{allow: func() bool { return ctx.Err() == nil }, out: hash}, io.LimitReader(file, a.Bytes+1), make([]byte, min(a.Bytes+1, 1<<20)))
	return err == nil && n == a.Bytes && hex.EncodeToString(hash.Sum(nil)) == a.SHA256
}

func (s *localArtifactStore) artifactSourcePath(ctx context.Context, a localArtifact) (string, bool) {
	root, err := workspacefs.OpenPath(filepath.Join(s.home.dataDir, "artifacts", a.ID))
	if err != nil {
		return "", false
	}
	defer root.Close()
	meta, err := workspacefs.OpenRegular(root, "source.json")
	if err != nil {
		return "", false
	}
	defer meta.Close()
	var source localArtifactSource
	raw, err := io.ReadAll(io.LimitReader(meta, 4097))
	if err != nil || len(raw) > 4096 || json.Unmarshal(raw, &source) != nil || source.RelativePath == "" {
		return "", false
	}
	rel := filepath.FromSlash(source.RelativePath)
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || filepath.Base(rel) != a.Name {
		return "", false
	}
	access, allowed := s.access(a)
	if !allowed {
		return "", false
	}
	grant, err := access.resolve()
	if err != nil {
		return "", false
	}
	candidate := filepath.Join(grant.Directory, rel)
	parent, err := workspacefs.OpenPath(filepath.Dir(candidate))
	if err != nil {
		return "", false
	}
	defer parent.Close()
	file, err := workspacefs.OpenRegular(parent, a.Name)
	if err != nil {
		return "", false
	}
	defer file.Close()
	if !artifactFileMatches(ctx, file, a) || !access.current(grant) {
		return "", false
	}
	return candidate, true
}

func (s *localArtifactStore) exportArtifactPresentation(ctx context.Context, a localArtifact, verified *os.File) (string, error) {
	info, err := s.artifactRecordInfo(a)
	if err != nil {
		return "", err
	}
	baseName := artifactPresentationFilename(a, s.artifactDisplayTitle(a, info.ModTime()))
	root, err := workspacefs.EnsurePath(filepath.Join(s.home.dataDir, "artifacts", "成品展示"))
	if err != nil {
		return "", err
	}
	defer root.Close()
	day := info.ModTime().Local().Format("2006-01-02")
	dir, err := workspacefs.EnsureDirectory(root, day)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	name := ""
	for i := 0; i < 100; i++ {
		candidate := artifactPresentationVariant(baseName, i)
		if existing, err := workspacefs.OpenRegular(dir, candidate); err == nil {
			matches := artifactFileMatches(ctx, existing, a)
			existing.Close()
			if matches {
				return filepath.Join(s.home.dataDir, "artifacts", "成品展示", day, candidate), nil
			}
			// This is a user-visible copy. Preserve edits and use another name.
			continue
		} else if os.IsNotExist(err) {
			name = candidate
			break
		} else {
			return "", err
		}
	}
	if name == "" {
		return "", errors.New("展示目录中已有过多同名文件")
	}
	stage := ".prepare-" + identity.RandomToken()
	defer dir.Remove(stage)
	out, err := dir.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	if _, err := verified.Seek(0, io.SeekStart); err != nil {
		out.Close()
		return "", err
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(attachmentGrantWriter{allow: func() bool { return ctx.Err() == nil }, out: io.MultiWriter(out, hash)}, io.LimitReader(verified, a.Bytes+1), make([]byte, min(a.Bytes+1, 1<<20)))
	if err == nil {
		err = out.Sync()
	}
	err = errors.Join(err, out.Close())
	if err != nil || n != a.Bytes || hex.EncodeToString(hash.Sum(nil)) != a.SHA256 {
		return "", errors.New("成品展示副本未通过内容校验")
	}
	if err := dir.Rename(stage, name); err != nil {
		return "", err
	}
	return filepath.Join(s.home.dataDir, "artifacts", "成品展示", day, name), nil
}

func artifactPresentationVariant(baseName string, index int) string {
	if index == 0 {
		return baseName
	}
	ext := filepath.Ext(baseName)
	return strings.TrimSuffix(baseName, ext) + "-原件" + strconv.Itoa(index) + ext
}

func (s *localArtifactStore) cleanupArtifactPresentations(ctx context.Context, a localArtifact, recordedAt time.Time, title string) {
	day := recordedAt.Local().Format("2006-01-02")
	root, err := workspacefs.OpenPath(filepath.Join(s.home.dataDir, "artifacts", "成品展示", day))
	if err != nil {
		return
	}
	defer root.Close()
	baseName := artifactPresentationFilename(a, title)
	for i := 0; i < 100 && ctx.Err() == nil; i++ {
		name := artifactPresentationVariant(baseName, i)
		file, err := workspacefs.OpenRegular(root, name)
		if err != nil {
			continue
		}
		matches := artifactFileMatches(ctx, file, a)
		file.Close()
		if matches {
			_ = root.Remove(name)
		}
	}
}

func (s *localArtifactStore) artifactRevealPath(ctx context.Context, a localArtifact) (string, error) {
	// Verify the immutable snapshot before selecting a source or writing a
	// display copy. The source hint may be absent for older works.
	verified, err := s.open(ctx, a, func() bool { _, allowed := s.access(a); return allowed })
	if err != nil {
		return "", err
	}
	defer verified.Close()
	if source, ok := s.artifactSourcePath(ctx, a); ok {
		return source, nil
	}
	return s.exportArtifactPresentation(ctx, a, verified)
}
