package projecttask

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"

	"wechat-bot/internal/tooltask"
)

type searchParams struct {
	Path      string   `json:"path"`
	Mode      string   `json:"mode,omitempty"`
	Content   string   `json:"content"`
	Encoding  string   `json:"encoding,omitempty"`
	Exclude   []string `json:"exclude_dirs,omitempty"`
	Limit     *int     `json:"limit,omitempty"`
	MaxFiles  *int     `json:"max_files,omitempty"`
	PageBytes *int64   `json:"page_bytes,omitempty"`
	Cursor    string   `json:"cursor,omitempty"`
}

// Store positions, never a plaintext path of an unmatched file. The MAC
// binds the counters and partial pattern state to this private grant, query
// and caller. Irrespective of cursor validity, all paths come from the host.
type searchPosition struct {
	Indexes                                  []int
	Branch, File                             string
	Offset, Newlines                         int64
	Prefix                                   int
	Bytes, Files, Matches, Skipped, Excluded int64
}
type searchPage struct {
	params                 searchParams
	root                   selectedRoot
	version                string
	key                    []byte
	needle                 []byte
	failure                []int
	queryNewlines          int64
	check                  func() error
	position               searchPosition
	resume                 bool
	files, limit, maxFiles int
	scanned, pageBytes     int64
	stop                   string
	hits                   []map[string]any
	buffer                 []byte
}

func (s *searchPage) sign(data []byte) []byte {
	h := hmac.New(sha256.New, s.key)
	h.Write(data)
	return h.Sum(nil)
}
func (s *searchPage) restore() error {
	data, err := base64.RawURLEncoding.Strict().DecodeString(s.params.Cursor)
	if err != nil || len(data) <= sha256.Size {
		return tooltask.ErrChanged
	}
	stamp, raw := data[:sha256.Size], data[sha256.Size:]
	if !hmac.Equal(stamp, s.sign(raw)) || json.Unmarshal(raw, &s.position) != nil || s.position.Prefix < 0 || s.position.Prefix >= len(s.needle) {
		return tooltask.ErrChanged
	}
	s.resume = true
	return nil
}

func (g selectedRoot) search(ctx context.Context, version, scope string, raw json.RawMessage, check func() error) (any, any, error) {
	var p searchParams
	if tooltask.Decode(raw, &p) != nil || p.Content == "" || p.Limit != nil && *p.Limit <= 0 || p.MaxFiles != nil && *p.MaxFiles < 0 || p.PageBytes != nil && *p.PageBytes < 0 {
		return nil, nil, tooltask.ErrInvalid
	}
	if p.Path == "" {
		p.Path = "."
	}
	if p.Mode == "" {
		p.Mode = "content"
	}
	if p.Encoding == "" {
		p.Encoding = "utf8"
	}
	if p.Mode != "content" && p.Mode != "name" || p.Encoding != "utf8" && (p.Mode != "content" || p.Encoding != "base64") {
		return nil, nil, tooltask.ErrInvalid
	}
	if p.Mode == "content" && !slices.Contains(g.Allow, "read") {
		return nil, nil, tooltask.ErrDenied
	}
	for _, name := range p.Exclude {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
			return nil, nil, tooltask.ErrInvalid
		}
	}
	if err := check(); err != nil {
		return nil, nil, err
	}
	s := searchPage{root: g, params: p, version: version, check: check, limit: 100, maxFiles: 1000, pageBytes: 8 << 20, hits: []map[string]any{}}
	if p.Limit != nil {
		s.limit = *p.Limit
	}
	if p.MaxFiles != nil {
		s.maxFiles = *p.MaxFiles
	}
	if p.PageBytes != nil {
		s.pageBytes = *p.PageBytes
	}
	s.needle = []byte(p.Content)
	if p.Encoding == "base64" {
		decoded, err := base64.StdEncoding.Strict().DecodeString(p.Content)
		if err != nil || len(decoded) == 0 {
			return nil, nil, tooltask.ErrInvalid
		}
		s.needle = decoded
	}
	// Page sizes may change between requests. Names, selection and the
	// literal query must not. An empty exclude list is the same as omitted.
	s.key = []byte(sumJSON([]any{"project-search-v1", scope, version, g.Identity, p.Path, p.Mode, p.Content, p.Encoding, strings.Join(p.Exclude, "\x00")}))
	if p.Cursor != "" {
		if err := s.restore(); err != nil {
			return nil, nil, err
		}
	}
	if p.Mode == "content" {
		// KMP carries the exact prefix over both physical reads and page
		// boundaries, even for a long line or a pattern larger than a page.
		s.queryNewlines = int64(bytes.Count(s.needle, []byte{'\n'}))
		s.failure = make([]int, len(s.needle))
		for i, j := 1, 0; i < len(s.needle); i++ {
			if i%(1<<20) == 0 {
				if err := check(); err != nil {
					return nil, nil, err
				}
			}
			for j > 0 && s.needle[i] != s.needle[j] {
				j = s.failure[j-1]
			}
			if s.needle[i] == s.needle[j] {
				j++
			}
			s.failure[i] = j
		}
		s.buffer = make([]byte, 256<<10)
	}
	dir, err := g.openDir(p.Path)
	if err == nil {
		dir.Close()
		err = s.walk(ctx, p.Path, "", nil)
	} else if p.Mode == "content" && p.Path != "." && errors.Is(err, tooltask.ErrDenied) {
		err = s.file(p.Path, "", nil)
	}
	if err != nil {
		if p.Cursor != "" && errors.Is(err, errMissing) {
			err = tooltask.ErrChanged
		}
		return nil, nil, err
	}
	if s.resume {
		return nil, nil, tooltask.ErrChanged
	}
	if err = check(); err != nil {
		return nil, nil, err
	}
	pos := s.position
	result := map[string]any{
		"path": p.Path, "mode": p.Mode, "encoding": p.Encoding, "matches": s.hits,
		"files_examined": s.files, "bytes_scanned": s.scanned, "total_bytes": pos.Bytes, "total_files": pos.Files, "total_matches": pos.Matches,
		"skipped_entries": pos.Skipped, "excluded_directories": pos.Excluded,
		"effective_limit": s.limit, "effective_page_bytes": s.pageBytes, "effective_max_files": s.maxFiles,
		"has_more": s.stop != "", "stop_reason": s.stop, "coverage_complete": s.stop == "" && pos.Skipped == 0 && pos.Excluded == 0,
	}
	if s.stop != "" {
		data, err := json.Marshal(pos)
		if err != nil {
			return nil, nil, err
		}
		p.Cursor = base64.RawURLEncoding.EncodeToString(append(s.sign(data), data...))
		result["next_cursor"] = p.Cursor
		return result, p, nil
	}
	return result, nil, nil
}

// Resume along the current branch only, without revisiting earlier files
// or holding directory handles for the entire walk. This is a live tree.
func (s *searchPage) walk(ctx context.Context, dir, parent string, indexes []int) error {
	items, skipped, err := s.root.entries(ctx, dir, s.check)
	if err != nil {
		return err
	}
	branch := sumJSON([]any{parent, dir, items})
	start := 0
	if s.resume {
		if len(indexes) >= len(s.position.Indexes) {
			return tooltask.ErrChanged
		}
		start = s.position.Indexes[len(indexes)]
		if start < 0 || start >= len(items) {
			return tooltask.ErrChanged
		}
	} else {
		s.position.Skipped += int64(skipped)
	}
	for i := start; i < len(items); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := items[i]
		name := path.Join(dir, item.Name)
		pos := append(indexes, i)
		if item.Directory {
			if slices.ContainsFunc(s.params.Exclude, func(x string) bool { return strings.EqualFold(x, item.Name) }) {
				if s.resume {
					return tooltask.ErrChanged
				}
				s.position.Excluded++
				continue
			}
			err = s.walk(ctx, name, branch, pos)
		} else {
			err = s.file(name, branch, pos)
		}
		if err != nil || s.stop != "" {
			return err
		}
		if s.resume {
			return tooltask.ErrChanged
		}
	}
	return nil
}

func (s *searchPage) boundary() string {
	switch {
	case len(s.hits) >= s.limit:
		return "limit"
	case s.maxFiles > 0 && s.files >= s.maxFiles:
		return "max_files"
	case s.pageBytes > 0 && s.scanned >= s.pageBytes:
		return "page_bytes"
	}
	return ""
}

func (s *searchPage) file(name, branch string, indexes []int) error {
	pos := &s.position
	if s.files%32 == 0 {
		if err := s.check(); err != nil {
			return err
		}
	}
	if s.resume {
		if pos.Branch != branch || !slices.Equal(pos.Indexes, indexes) {
			return tooltask.ErrChanged
		}
		s.resume = false
	} else {
		pos.Branch, pos.Indexes, pos.File = branch, indexes, ""
		pos.Offset, pos.Prefix, pos.Newlines = 0, 0, 0
	}
	if reason := s.boundary(); reason != "" {
		s.stop = reason
		return nil
	}
	s.files++
	if s.params.Mode == "name" {
		pos.Files++
		if strings.Contains(path.Base(name), s.params.Content) {
			s.hits = append(s.hits, map[string]any{"path": name})
			pos.Matches++
		}
		return nil
	}
	f, revision, err := s.root.openFile(s.version, name)
	if err != nil {
		if pos.File != "" {
			return tooltask.ErrChanged
		}
		if len(indexes) == 0 {
			return err
		}
		pos.Skipped++
		return nil
	}
	defer f.Close()
	if pos.File != "" && (pos.File != revision || pos.Offset > f.Size) {
		return tooltask.ErrChanged
	}
	if pos.File == "" {
		pos.Files++
	}
	pos.File = revision
	for pos.Offset < f.Size {
		if s.scanned > 0 && (pos.Offset > 0 || s.scanned%(1<<20) == 0) {
			if err := s.check(); err != nil {
				return err
			}
		}
		count := min(int64(len(s.buffer)), f.Size-pos.Offset)
		if s.pageBytes > 0 {
			count = min(count, s.pageBytes-s.scanned)
		}
		data := s.buffer[:count]
		if _, err := f.ReadAt(data, pos.Offset); err != nil {
			return tooltask.ErrChanged
		}
		for _, b := range data {
			pos.Offset++
			pos.Bytes++
			s.scanned++
			if b == '\n' {
				pos.Newlines++
			}
			for pos.Prefix > 0 && b != s.needle[pos.Prefix] {
				pos.Prefix = s.failure[pos.Prefix-1]
			}
			if b == s.needle[pos.Prefix] {
				pos.Prefix++
			}
			if pos.Prefix == len(s.needle) {
				s.hits = append(s.hits, map[string]any{
					"path": name, "resource_version": revision, "offset": pos.Offset - int64(len(s.needle)),
					"length": len(s.needle), "line": pos.Newlines - s.queryNewlines + 1,
				})
				pos.Matches++
				pos.Prefix = s.failure[pos.Prefix-1]
				if len(s.hits) >= s.limit && pos.Offset < f.Size {
					s.stop = "limit"
					return nil
				}
			}
		}
		if s.pageBytes > 0 && s.scanned >= s.pageBytes && pos.Offset < f.Size {
			s.stop = "page_bytes"
			return nil
		}
	}
	return nil
}
