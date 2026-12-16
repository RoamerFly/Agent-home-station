package projecttask

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/localinput"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

var errMissing = errors.New("not_found")

// Protect known private state even in a selected project. A grant is for a
// project directory, never the user's whole disk or the tool's own state.
func publicPath(path string) bool {
	if !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.ContainsAny(path, ":\x00") {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(filepath.ToSlash(path)), "/") {
		if part == "" || strings.TrimRight(part, " .") != part || strings.HasPrefix(part, stagingPrefix) || strings.HasPrefix(part, ".env") || strings.HasPrefix(part, ".settings-") || strings.HasPrefix(part, "plugins.sqlite") {
			return false
		}
		switch part {
		case ".git", ".ssh", ".aws", ".azure", ".gnupg", ".codex", ".npmrc", ".netrc", "id_rsa", "id_ed25519", "credentials", "credentials.json", "secrets.json", "cookies", "cookies.db", "cookies.json", "login data", "main_setting", "authority", "legacy-admin", "plugin-host", "provider-key", "admin-password", "component-tasks", grantFile, grantFile + ".lock":
			return false
		}
		switch filepath.Ext(part) {
		case ".pem", ".key", ".pfx", ".p12":
			return false
		}
	}
	return true
}

// Query responses are transient. The durable component ledger must never
// retain directory contents or file bytes, even when the task ID is reused.
type QueryReply struct {
	Protocol      int    `json:"protocol"`
	Caller        string `json:"caller"`
	Tool          string `json:"tool"`
	TaskID        string `json:"task_id"`
	Operation     string `json:"operation"`
	State         string `json:"state"`
	ErrorCode     string `json:"error_code,omitempty"`
	Authorization string `json:"authorization_version,omitempty"`
	Result        any    `json:"result,omitempty"`
	Continuation  any    `json:"continuation,omitempty"`
}

func (a Access) checkRevision(ctx context.Context, revision string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.withRegistry(false, func(_ string, current registry) error {
		if sumJSON(current) != revision {
			return tooltask.ErrChanged
		}
		return nil
	})
}

func (a Access) Query(ctx context.Context, req tooltask.Request) QueryReply {
	return a.QueryAt(ctx, req, "")
}

// A caller can pin a narrower invocation to the version it just inspected.
// A version alone never conveys rights or restores a previous grant.
func (a Access) QueryAt(ctx context.Context, req tooltask.Request, expected string) QueryReply {
	return a.QueryBinary(ctx, req, expected, "")
}

// Process output belongs to an exact tool build, even across invocations.
func (a Access) QueryBinary(ctx context.Context, req tooltask.Request, expected, binary string) QueryReply {
	r := QueryReply{Protocol: tooltask.Protocol, Caller: a.Caller, Tool: ID, State: "rejected", ErrorCode: "invalid_request"}
	if req.Protocol != r.Protocol || req.Caller != a.Caller || req.Tool != ID || req.Action != "query" || !idPattern.MatchString(req.TaskID) || !idPattern.MatchString(req.Operation) || !bytes.HasPrefix(bytes.TrimSpace(req.Parameters), []byte("{")) {
		return r
	}
	r.TaskID, r.Operation = req.TaskID, req.Operation
	w, err := a.snapshot()
	if err == nil && expected != "" {
		page, e := agenthost.PageDirectories(w.scope, w.directories, agenthost.DirectoryQuery{})
		if e != nil || page.Version != expected {
			err = tooltask.ErrChanged
		}
	}
	if err == nil {
		var value, more any
		var version string
		check := func() error { return a.checkRevision(ctx, w.revision) }
		if req.Operation == ProcessRead {
			version, value, more, err = a.readProcess(ctx, w, req, binary, check)
		} else {
			version, value, more, err = w.query(ctx, req, check)
		}
		if err == nil {
			fresh, e := a.snapshot()
			if e != nil || fresh.scope != w.scope || sumJSON(fresh.directories) != sumJSON(w.directories) {
				err = tooltask.ErrChanged
			}
		}
		if err == nil && ctx.Err() == nil {
			r.State, r.ErrorCode, r.Authorization, r.Result, r.Continuation = "completed", "", version, value, more
			if more != nil {
				r.State = "partial"
			}
			return r
		}
	}
	switch {
	case ctx.Err() != nil:
		r.ErrorCode = "interrupted"
	case errors.Is(err, errNotEmpty), errors.Is(err, errTreeBlocked), errors.Is(err, errTreeVolume):
		r.ErrorCode = err.Error()
	case errors.Is(err, errMissing):
		r.ErrorCode = "not_found"
	case errors.Is(err, tooltask.ErrInvalid):
		r.ErrorCode = "invalid_request"
	case errors.Is(err, tooltask.ErrChanged):
		r.ErrorCode = "resource_changed"
	default:
		r.ErrorCode = "access_denied"
	}
	return r
}

func (w workspace) query(ctx context.Context, req tooltask.Request, check func() error) (string, any, any, error) {
	var params agenthost.DirectoryQuery
	if req.Operation == "server_status" {
		if len(req.Resources) != 0 || tooltask.Decode(req.Parameters, &params) != nil || params.Limit != nil && *params.Limit <= 0 {
			return "", nil, nil, tooltask.ErrInvalid
		}
	} else if len(req.Resources) != 1 {
		return "", nil, nil, tooltask.ErrInvalid
	}
	page, err := agenthost.PageDirectories(w.scope, w.directories, params)
	if err != nil {
		return "", nil, nil, tooltask.ErrChanged
	}
	if req.Operation == "server_status" {
		if page.Next != "" {
			params.Cursor = page.Next
			return page.Version, page, params, nil
		}
		return page.Version, page, nil, nil
	}
	grant, ok := w.roots[req.Resources[0]]
	if !ok {
		return "", nil, nil, tooltask.ErrDenied
	}
	var result, next any
	switch req.Operation {
	case "server_copy_preview":
		result, next, err = grant.previewCopyTree(w, req.Resources[0], req.Parameters, check)
	case "server_delete_preview":
		result, next, err = grant.previewTree(w, req.Resources[0], req.Parameters, check)
	case "server_list":
		if !slices.Contains(grant.Allow, "list") {
			return "", nil, nil, tooltask.ErrDenied
		}
		result, next, err = grant.list(ctx, page.Version, req.Parameters, check)
	case "server_search":
		if !slices.Contains(grant.Allow, "search") {
			return "", nil, nil, tooltask.ErrDenied
		}
		result, next, err = grant.search(ctx, page.Version, w.scope, req.Parameters, check)
	case "server_read":
		if !slices.Contains(grant.Allow, "read") {
			return "", nil, nil, tooltask.ErrDenied
		}
		result, next, err = grant.read(page.Version, req.Parameters, check)
	default:
		err = tooltask.ErrInvalid
	}
	return page.Version, result, next, err
}

func (g selectedRoot) openDir(path string) (*os.Root, error) {
	if path != "." && (!fs.ValidPath(path) || strings.Contains(path, `\`) || !publicPath(filepath.FromSlash(path))) {
		return nil, tooltask.ErrDenied
	}
	base, err := workspacefs.OpenPath(g.Path)
	if err != nil {
		return nil, tooltask.ErrDenied
	}
	defer base.Close()
	current, err := workspacefs.OpenDirectory(base, ".")
	if err != nil {
		return nil, tooltask.ErrDenied
	}
	defer current.Close()
	if id, e := identity(current, g.Path); e != nil || id != g.Identity {
		return nil, tooltask.ErrChanged
	}
	dir, err := workspacefs.OpenExistingDirectory(base, filepath.FromSlash(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errMissing
	}
	if err != nil {
		return nil, tooltask.ErrDenied
	}
	handle, err := workspacefs.OpenDirectory(dir, ".")
	if err == nil {
		_, err = identity(handle, filepath.Join(g.Path, filepath.FromSlash(path)))
		handle.Close()
	}
	if err != nil {
		dir.Close()
		return nil, tooltask.ErrDenied
	}
	return dir, nil
}

// Only the visible names are shared by listing and recursive search.
// A skipped entry never becomes an alternate route to its contents.
func (g selectedRoot) entries(ctx context.Context, path string, check func() error) ([]entry, int, error) {
	dir, err := g.openDir(path)
	if err != nil {
		return nil, 0, err
	}
	defer dir.Close()
	f, err := workspacefs.OpenDirectory(dir, ".")
	if err != nil {
		return nil, 0, tooltask.ErrDenied
	}
	defer f.Close()
	entries := []entry{}
	skipped := 0
	for {
		if err := check(); err != nil {
			return nil, 0, err
		}
		batch, err := f.ReadDir(128)
		if err != nil && err != io.EOF {
			return nil, 0, tooltask.ErrDenied
		}
		for _, d := range batch {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			if !publicPath(d.Name()) || d.Type()&os.ModeSymlink != 0 {
				continue
			}
			var file *os.File
			var e error
			if d.IsDir() {
				file, e = workspacefs.OpenDirectory(dir, d.Name())
			} else {
				file, e = workspacefs.OpenRegular(dir, d.Name())
			}
			if e != nil {
				skipped++
				continue
			}
			_, e = identity(file, filepath.Join(g.Path, filepath.FromSlash(path), d.Name()))
			file.Close()
			if e == nil {
				entries = append(entries, entry{d.Name(), d.IsDir()})
			} else {
				skipped++
			}
		}
		if err == io.EOF {
			break
		}
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.Name, b.Name) })
	return entries, skipped, nil
}

type listParams struct {
	Path   string `json:"path"`
	Cursor string `json:"cursor,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
}
type entry struct {
	Name      string `json:"name"`
	Directory bool   `json:"directory"`
}

func (g selectedRoot) list(ctx context.Context, version string, raw json.RawMessage, check func() error) (any, any, error) {
	var p listParams
	if tooltask.Decode(raw, &p) != nil || p.Limit != nil && *p.Limit <= 0 {
		return nil, nil, tooltask.ErrInvalid
	}
	if p.Path == "" {
		p.Path = "."
	}
	entries, _, err := g.entries(ctx, p.Path, check)
	if err != nil {
		return nil, nil, err
	}
	revision := sumJSON([]any{version, g.Identity, p.Path, entries})
	limit, offset := 200, 0
	if p.Limit != nil {
		limit = *p.Limit
	}
	if p.Cursor != "" {
		before, pos, ok := strings.Cut(p.Cursor, ":")
		offset, err = strconv.Atoi(pos)
		if !ok || before != revision || err != nil || offset <= 0 || offset >= len(entries) || strconv.Itoa(offset) != pos {
			return nil, nil, tooltask.ErrChanged
		}
	}
	end := offset + min(limit, len(entries)-offset)
	result := map[string]any{"path": p.Path, "offset": offset, "limit": limit, "total": len(entries), "entries": entries[offset:end], "resource_version": revision}
	if end < len(entries) {
		p.Cursor = revision + ":" + strconv.Itoa(end)
		result["next_cursor"] = p.Cursor
		return result, p, nil
	}
	return result, nil, nil
}

// The read and search operations must agree on the exact file version.
func (g selectedRoot) openFile(version, name string) (*localinput.File, string, error) {
	if !fs.ValidPath(name) || strings.Contains(name, `\`) || !publicPath(filepath.FromSlash(name)) {
		return nil, "", tooltask.ErrDenied
	}
	rel := filepath.FromSlash(name)
	dir, err := g.openDir(filepath.ToSlash(filepath.Dir(rel)))
	if err != nil {
		return nil, "", err
	}
	defer dir.Close()
	st, err := dir.Lstat(filepath.Base(rel))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", errMissing
	}
	if err != nil || !st.Mode().IsRegular() {
		return nil, "", tooltask.ErrDenied
	}
	path := filepath.Join(g.Path, rel)
	f, err := localinput.Open(path)
	if err != nil {
		return nil, "", tooltask.ErrDenied
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) {
		f.Close()
		return nil, "", tooltask.ErrChanged
	}
	if _, err = identity(f.File, path); err != nil {
		f.Close()
		return nil, "", err
	}
	revision, e := g.fileVersion(version, f)
	if e != nil {
		f.Close()
		return nil, "", e
	}
	return f, revision, nil
}

func (g selectedRoot) fileVersion(version string, f *localinput.File) (string, error) {
	change, e := fileChangeTime(f.File)
	if e != nil {
		return "", e
	}
	return sumJSON([]any{version, g.Identity, f.Revision, change}), nil
}

func fileChangeTime(f *os.File) (int64, error) {
	// FILE_BASIC_INFO.ChangeTime also changes if a same-size edit restores
	// the previous last-write timestamp. Do not combine those two files.
	// Windows requires an aligned FILE_BASIC_INFO (four 64-bit times,
	// followed by attributes and padding), not a byte-aligned buffer.
	var basic struct {
		Creation, Access, Write, Change int64
		Attributes                      uint32
		_                               uint32
	}
	if windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil {
		return 0, tooltask.ErrDenied
	}
	return basic.Change, nil
}

// A full-file precondition for server_edit is distinct from the digest
// of one response page. Hash the same pinned file, without retaining it.
func pinnedSHA256(r io.ReaderAt, size int64, check func() error) (string, error) {
	return hashWithProgress(r, size, func(int64) error { return check() })
}

func hashWithProgress(r io.ReaderAt, size int64, check func(int64) error) (string, error) {
	stream := io.NewSectionReader(r, 0, size)
	h := sha256.New()
	for left := size; left > 0; {
		if e := check(size - left); e != nil {
			return "", e
		}
		n, e := io.CopyN(h, stream, min(left, 1<<20))
		if e != nil {
			return "", tooltask.ErrChanged
		}
		left -= n
	}
	return hex.EncodeToString(h.Sum(nil)), check(size)
}

type readParams struct {
	Path            string `json:"path"`
	Offset          int64  `json:"offset"`
	Length          *int64 `json:"length,omitempty"`
	PageBytes       *int64 `json:"page_bytes,omitempty"`
	IncludeSHA256   bool   `json:"include_sha256,omitempty"`
	ResourceVersion string `json:"resource_version,omitempty"`
	Encoding        string `json:"encoding,omitempty"`
}

// OpenRead pins one file for a host-side read-only handoff. Use the
// same visibility, registry and path checks as a server_read query.
func (a Access) OpenRead(ctx context.Context, expected, root, path, resource string) (*localinput.File, string, error) {
	w, err := a.snapshot()
	if err != nil || expected == "" {
		return nil, "", tooltask.ErrDenied
	}
	p, err := agenthost.PageDirectories(w.scope, w.directories, agenthost.DirectoryQuery{})
	g, ok := w.roots[root]
	if err != nil || p.Version != expected || !ok || !slices.Contains(g.Allow, "read") {
		return nil, "", tooltask.ErrDenied
	}
	f, rev, err := g.openFile(expected, path)
	if err != nil {
		return nil, "", err
	}
	if resource != "" && resource != rev || a.checkRevision(ctx, w.revision) != nil {
		f.Close()
		return nil, "", tooltask.ErrChanged
	}
	return f, rev, nil
}

func (g selectedRoot) read(version string, raw json.RawMessage, check func() error) (any, any, error) {
	var p readParams
	if tooltask.Decode(raw, &p) != nil || p.Offset < 0 || p.Length != nil && *p.Length < 0 || p.PageBytes != nil && *p.PageBytes < 1 || p.Encoding != "" && p.Encoding != "base64" && p.Encoding != "utf8" {
		return nil, nil, tooltask.ErrInvalid
	}
	f, revision, err := g.openFile(version, p.Path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	if p.ResourceVersion != "" && p.ResourceVersion != revision {
		return nil, nil, tooltask.ErrChanged
	}
	remaining := f.Size - p.Offset
	if remaining < 0 || p.Length != nil && *p.Length > remaining {
		return nil, nil, tooltask.ErrInvalid
	}
	if p.Length != nil {
		remaining = *p.Length
	}
	page := int64(64 << 10)
	if p.PageBytes != nil {
		page = *p.PageBytes
	}
	size := min(remaining, page)
	section := io.NewSectionReader(f, p.Offset, size)
	var buf bytes.Buffer
	for left := size; left > 0; {
		if err = check(); err != nil {
			return nil, nil, err
		}
		n, e := io.CopyN(&buf, section, min(left, 1<<20))
		if e != nil {
			return nil, nil, tooltask.ErrChanged
		}
		left -= n
	}
	data := buf.Bytes()
	encoding := p.Encoding
	if encoding == "" {
		encoding = "utf8"
		if !utf8.Valid(data) {
			encoding = "base64"
		}
	}
	var content string
	if encoding == "base64" {
		content = base64.StdEncoding.EncodeToString(data)
	} else {
		if !utf8.Valid(data) {
			// A UTF-8 page may end in the middle of a character. Do not silently
			// consume that prefix: continue from the exact next byte.
			if size < remaining {
				start := len(data) - 1
				for start > 0 && !utf8.RuneStart(data[start]) {
					start--
				}
				if !utf8.FullRune(data[start:]) {
					data = data[:start]
				}
			}
			if len(data) == 0 || !utf8.Valid(data) {
				return nil, nil, tooltask.ErrInvalid
			}
			size = int64(len(data))
		}
		content = string(data)
	}
	hash := sha256.Sum256(data)
	result := map[string]any{"path": p.Path, "encoding": encoding, "content": content, "offset": p.Offset, "bytes": size, "page_bytes": page, "length": remaining, "file_bytes": f.Size, "page_sha256": hex.EncodeToString(hash[:]), "resource_version": revision}
	if p.IncludeSHA256 {
		digest, err := pinnedSHA256(f, f.Size, check)
		if err != nil {
			return nil, nil, err
		}
		result["file_sha256"] = digest
	}
	if size < remaining {
		p.Offset += size
		remaining -= size
		p.Length = &remaining
		p.ResourceVersion = revision
		return result, p, nil
	}
	return result, nil, nil
}
