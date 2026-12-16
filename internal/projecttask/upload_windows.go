package projecttask

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

var errClosed = errors.New("upload_closed")

// Upload offsets describe the replacement payload, independent of the
// offset/length of the interval it will replace in an existing file.
type uploadSpec struct {
	ID     string `json:"id"`
	Total  int64  `json:"total_bytes"`
	SHA256 string `json:"sha256"`
	Offset int64  `json:"offset"`
	Prefix string `json:"prefix_sha256,omitempty"`
	Probe  bool   `json:"probe,omitempty"`
	Abort  bool   `json:"abort,omitempty"`
}

func (u *uploadSpec) valid(n int64) bool {
	if !idPattern.MatchString(u.ID) || u.Total <= 0 || u.Offset < 0 || u.Offset >= u.Total || n > u.Total-u.Offset || u.Abort && u.Probe || (n == 0) != (u.Abort || u.Probe) {
		return false
	}
	u.SHA256 = strings.ToLower(u.SHA256)
	u.Prefix = strings.ToLower(u.Prefix)
	valid := func(v string) bool { b, e := hex.DecodeString(v); return e == nil && len(b) == sha256.Size }
	return valid(u.SHA256) && (u.Offset == 0 && u.Prefix == "" || u.Offset > 0 && valid(u.Prefix))
}

// Copy pages are pulled directly from a versioned source. Only the page
// budget may change between requests. The digest is already in the request.
type copyTransfer struct {
	ID        string `json:"id"`
	Total     int64  `json:"total_bytes"`
	PageBytes int64  `json:"page_bytes"`
	Offset    int64  `json:"offset"`
	Prefix    string `json:"prefix_sha256,omitempty"`
	Probe     bool   `json:"probe,omitempty"`
	Abort     bool   `json:"abort,omitempty"`
}

func (t *copyTransfer) valid() bool {
	if !idPattern.MatchString(t.ID) || t.Total < 0 || t.PageBytes <= 0 || t.Offset < 0 || t.Offset > t.Total || t.Offset > 0 && t.Offset == t.Total || t.Abort && t.Probe {
		return false
	}
	if t.Offset == 0 {
		return t.Prefix == ""
	}
	t.Prefix = strings.ToLower(t.Prefix)
	raw, err := hex.DecodeString(t.Prefix)
	return err == nil && len(raw) == sha256.Size
}

func (p changeSpec) transferSpec() *uploadSpec {
	if b := p.Batch; b != nil && p.Directory != nil {
		return &uploadSpec{ID: b.ID, Total: int64(p.Directory.Entries), Offset: int64(b.Offset), Prefix: b.Prefix, Probe: b.Probe, Abort: b.Abort}
	}
	if t := p.Transfer; t != nil {
		return &uploadSpec{ID: t.ID, Total: t.Total, Offset: t.Offset, Prefix: t.Prefix, Probe: t.Probe, Abort: t.Abort, SHA256: p.Expected}
	}
	return p.Upload
}

// HashState is private: SHA-256 carries up to 63 bytes of unprocessed
// input. It must never be copied into the task ledger or continuation.
type uploadPosition struct {
	Entries    int    `json:"entries,omitempty"`
	Manifest   string `json:"manifest,omitempty"`
	CopyParent string `json:"copy_parent,omitempty"`
	FirstTask  string `json:"first_task,omitempty"`
	Binding    string
	Identity   string
	Offset     int64
	Change     int64
	Prefix     string
	HashState  []byte
	Sealed     bool
	Closed     bool
	MAC        []byte
}

func (pos uploadPosition) sign(key string) []byte {
	pos.MAC = nil
	mac := hmac.New(sha256.New, []byte(key))
	raw, _ := json.Marshal(pos)
	mac.Write(raw)
	return mac.Sum(nil)
}

func (pos uploadPosition) save(folder, key string) error {
	pos.MAC = pos.sign(key)
	raw, err := json.Marshal(pos)
	if err != nil {
		return err
	}
	return hostfile.WritePrivate(filepath.Join(folder, "position.json"), raw)
}

func (a Access) uploadFolder(id string) (string, error) {
	scope, err := a.scope()
	if err != nil {
		return "", err
	}
	state, err := a.statePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(state, "component-tasks", ID, "uploads", sumJSON([]string{scope, id})), nil
}

func loadPosition(parent *os.File, folder string) (uploadPosition, error) {
	var pos uploadPosition
	f, err := relativeFile(parent, "position.json", false)
	if err != nil {
		return pos, err
	}
	defer f.Close()
	if _, err = identity(f, filepath.Join(folder, "position.json")); err != nil {
		return pos, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(raw) > 4096 || tooltask.Decode(raw, &pos) != nil {
		return pos, tooltask.ErrChanged
	}
	return pos, nil
}

func readPosition(parent *os.File, folder, key, binding string) (uploadPosition, error) {
	pos, err := loadPosition(parent, folder)
	if err != nil {
		return pos, err
	}
	if pos.Binding != binding || !hmac.Equal(pos.MAC, pos.sign(key)) {
		return pos, tooltask.ErrChanged
	}
	if pos.Closed {
		return pos, errClosed
	}
	if pos.Sealed {
		return pos, errRecovery
	}
	return pos, nil
}

func (pos uploadPosition) resume(f *os.File, probe bool, check func() error) (hash.Hash, error) {
	h := sha256.New()
	st, err := f.Stat()
	if err != nil || st.Size() < pos.Offset {
		return nil, tooltask.ErrChanged
	}
	stamp, err := fileChangeTime(f)
	if err != nil {
		return nil, err
	}
	// Ordinary sequential requests restore a constant-size digest. Re-check
	// the bytes on probes, unexpected changes and interrupted appends. The
	// complete input is always hashed anew while building the final output.
	if !probe && st.Size() == pos.Offset && stamp == pos.Change && len(pos.HashState) > 0 {
		if err = h.(encoding.BinaryUnmarshaler).UnmarshalBinary(pos.HashState); err != nil {
			return nil, tooltask.ErrChanged
		}
	} else {
		for left := pos.Offset; left > 0; {
			if err = check(); err != nil {
				return nil, err
			}
			n, e := io.CopyN(h, f, min(left, 1<<20))
			if e != nil {
				return nil, tooltask.ErrChanged
			}
			left -= n
		}
	}
	if pos.Offset > 0 && hex.EncodeToString(h.Sum(nil)) != pos.Prefix {
		return nil, tooltask.ErrChanged
	}
	if st.Size() > pos.Offset {
		// The prior process stopped between flushing bytes and acknowledging
		// them. Only the verified, committed prefix is part of the transfer.
		if err = check(); err != nil {
			return nil, err
		}
		if err = f.Truncate(pos.Offset); err != nil {
			return nil, err
		}
	}
	_, err = f.Seek(pos.Offset, io.SeekStart)
	return h, err
}

func (p changeSpec) partial(pos uploadPosition, out *tooltask.Outcome) {
	next := map[string]any{"path": p.Path}
	if p.Batch != nil {
		b := *p.Batch
		b.Offset, b.Prefix, b.Probe, b.Abort = pos.Entries, pos.Manifest, false, false
		next["batch"], next["directory"], next["source"], next["resource_version"], next["expected_sha256"] = b, p.Directory, p.Source, p.ResourceVersion, p.Expected
	} else if p.Transfer != nil {
		t := *p.Transfer
		t.Offset, t.Prefix, t.Probe, t.Abort = pos.Offset, pos.Prefix, false, false
		next["transfer"], next["source"], next["resource_version"], next["expected_sha256"] = t, p.Source, p.ResourceVersion, p.Expected
	} else {
		u := *p.Upload
		u.Offset, u.Prefix, u.Probe, u.Abort = pos.Offset, pos.Prefix, false, false
		next["upload"] = u
	}
	if p.Batch == nil && p.Transfer == nil && p.Expected != "" {
		next["expected_sha256"] = p.Expected
		next["offset"] = p.Offset
		if p.Length != nil {
			next["length"] = *p.Length
		}
	}
	out.Progress.Processed = pos.processed(p)
	if pos.Offset > 0 {
		out.Artifacts = []tooltask.Artifact{{Ref: "staged", Bytes: pos.Offset, SHA256: pos.Prefix}}
	}
	out.Continuation, _ = json.Marshal(next)
}

func uploadBinding(w workspace, req tooltask.Request, binary string, g selectedRoot, p changeSpec) string {
	u := p.transferSpec()
	if p.Batch != nil {
		return sumJSON([]any{"copy-tree-v1", w.scope, binary, req.Operation, req.Resources, w.roots[req.Resources[0]].Identity, g.Identity, p.Source, p.ResourceVersion, p.Path, p.Expected, p.Directory, u.ID})
	}
	if p.Transfer != nil {
		return sumJSON([]any{"copy-v1", w.scope, binary, req.Operation, req.Resources, w.roots[req.Resources[0]].Identity, g.Identity, p.Source, p.ResourceVersion, p.Path, p.Expected, u.ID, u.Total})
	}
	return sumJSON([]any{"upload-v1", w.scope, binary, req.Operation, req.Resources, g.Identity, p.Path, p.Expected, p.Offset, p.Length, u.ID, u.Total, u.SHA256})
}

// A per-transfer lock orders different task IDs, while the normal job
// ledger handles replay of the same task. No bytes are put in the selected
// project until the final request passes the original publish checks.
func (a Access) upload(w workspace, req tooltask.Request, binary string, g selectedRoot, p changeSpec, data io.Reader, tree *treePage, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, journal *publication) error {
	u := p.transferSpec()
	folder, err := a.uploadFolder(u.ID)
	if err != nil {
		return err
	}
	binding := uploadBinding(w, req, binary, g, p)
	out.Progress = tooltask.Progress{Unit: "bytes", Total: u.Total}
	if p.Batch != nil {
		out.Progress.Unit = "entries"
	}
	check := func() error { return checkpoint(out.Progress) }
	if err = check(); err != nil {
		return err
	}
	open := workspacefs.OpenPath
	starting := u.Offset == 0 && !u.Probe && !u.Abort
	if starting {
		open = workspacefs.EnsurePath
	}
	dir, err := open(folder)
	if err != nil {
		return tooltask.ErrChanged
	}
	defer dir.Close()
	parent, err := workspacefs.OpenDirectory(dir, ".")
	if err != nil {
		return tooltask.ErrDenied
	}
	defer parent.Close()
	if _, err = identity(parent, folder); err != nil {
		return err
	}
	unlock, err := hostfile.Lock(filepath.Join(folder, "transfer.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	if err = check(); err != nil {
		return err
	}
	pos, err := readPosition(parent, folder, w.scope, binding)
	create := errors.Is(err, errMissing) && starting
	if err != nil && !create {
		return err
	}
	if !create && !u.Abort && pos.CopyParent != journal.copyParent {
		return tooltask.ErrChanged
	}
	if !u.Probe && !pos.matches(p) {
		return tooltask.ErrChanged
	}
	f, err := openRelativeFile(parent, "payload", create, true)
	if err != nil {
		return err
	}
	defer func() {
		if f != nil {
			f.Close()
		}
	}()
	filePath := filepath.Join(folder, "payload")
	id, err := identity(f, filePath)
	if err != nil {
		return err
	}
	if create {
		pos = uploadPosition{CopyParent: journal.copyParent, FirstTask: req.TaskID, Identity: id, Binding: binding}
		if err = pos.save(folder, w.scope); err != nil {
			_ = discardPinned(f)
			return err
		}
	} else if pos.Identity != id {
		return tooltask.ErrChanged
	}
	out.Progress.Processed = pos.processed(p)
	finish := func() error {
		if discardPinned(f) != nil || (uploadPosition{Binding: binding, Closed: true}).save(folder, w.scope) != nil {
			return errRecovery
		}
		return nil
	}
	if u.Abort {
		err = commit(func() error {
			if e := (uploadPosition{Binding: binding, Sealed: true}).save(folder, w.scope); e != nil {
				return e
			}
			return finish()
		})
		if err != nil {
			return err
		}
		return tooltask.ErrCancelled
	}
	if tree != nil && !tree.matches(pos) {
		return tooltask.ErrChanged
	}
	h, err := pos.resume(f, u.Probe, check)
	if err != nil {
		return err
	}
	if u.Probe {
		if err = check(); err != nil {
			return err
		}
		p.partial(pos, out)
		return nil
	}
	if tree != nil && tree.end < len(tree.snapshot.items) || tree == nil && pos.Offset+p.Bytes < u.Total {
		pageHash := sha256.New()
		dest := io.MultiWriter(f, h, pageHash)
		if tree != nil {
			p.Bytes, err = tree.appendTo(dest, pos.Entries, check, journal)
			if err != nil {
				return err
			}
			pos.Entries = tree.end
			pos.Manifest = copyPrefix(tree.snapshot.items[:tree.end])
		} else {
			for left := p.Bytes; left > 0; {
				if err = check(); err != nil {
					return err
				}
				n, e := io.CopyN(dest, data, min(left, 1<<20))
				if e != nil {
					return e
				}
				left -= n
				journal.event("append_chunk")
			}
		}
		if err = f.Sync(); err != nil {
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
		f, err = relativeFile(parent, "payload", false)
		if err != nil {
			return err
		}
		current, e := identity(f, filePath)
		if e != nil || current != id {
			return tooltask.ErrChanged
		}
		if p.Transfer != nil || tree != nil {
			saved, e := pinnedSHA256(io.NewSectionReader(f, pos.Offset, p.Bytes), p.Bytes, check)
			if e != nil {
				return e
			}
			if saved != hex.EncodeToString(pageHash.Sum(nil)) {
				return tooltask.ErrChanged
			}
		}
		pos.Offset += p.Bytes
		if st, e := f.Stat(); e != nil || st.Size() != pos.Offset {
			return tooltask.ErrChanged
		}
		pos.Change, err = fileChangeTime(f)
		if err != nil {
			return err
		}
		pos.Prefix = hex.EncodeToString(h.Sum(nil))
		pos.HashState, err = h.(encoding.BinaryMarshaler).MarshalBinary()
		if err != nil {
			return err
		}
		if tree != nil {
			if _, err = tree.read(); err != nil {
				return err
			}
		}
		if err = commit(func() error { return pos.save(folder, w.scope) }); err != nil {
			return err
		}
		journal.event("append_confirmed")
		p.partial(pos, out)
		return nil
	}
	// Failed validation or cancellation leaves the previous position intact.
	journal.seal = func() error {
		sealed := pos
		sealed.Sealed = true
		sealed.HashState = nil
		return sealed.save(folder, w.scope)
	}
	publish := func(fn func() error) error {
		return commit(func() error {
			if e := fn(); e != nil {
				if errors.Is(e, errRecovery) || pos.save(folder, w.scope) != nil {
					return errRecovery
				}
				return e
			}
			return finish()
		})
	}
	prefix := io.NewSectionReader(f, 0, pos.Offset)
	if tree != nil {
		return a.publishTree(tree, p, prefix, out, checkpoint, publish, journal)
	}
	// A final file chunk is streamed directly alongside the pinned prefix.
	p.Bytes, p.Digest = u.Total, u.SHA256
	source := io.MultiReader(prefix, data)
	if p.Transfer != nil {
		// Never enter edit mode for a copy.
		p.Expected = ""
	}
	artifact, err := g.writeFile(p, source, func(tooltask.Progress) error { return check() }, publish, journal)
	if err != nil {
		return err
	}
	out.Progress.Processed = u.Total
	out.Artifacts = []tooltask.Artifact{artifact}
	return nil
}
