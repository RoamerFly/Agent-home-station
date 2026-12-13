package projecttask

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
)

func (g selectedRoot) canReadTree(recursive bool) bool {
	return slices.Contains(g.Allow, "list") && slices.Contains(g.Allow, "read") && (!recursive || slices.Contains(g.Allow, "recursive"))
}

// Object versions bind the exact input, whereas the content digest must
// survive a copy across volumes and the destination's inherited ACLs.
func (t treeSnapshot) copyArtifact() tooltask.Artifact {
	items := slices.Clone(t.items)
	for i := range items {
		items[i].Version = ""
	}
	return tooltask.Artifact{Ref: "output", Bytes: t.bytes, SHA256: sumJSON(items)}
}

func (s treeSlot) snapshot(recursive, source bool, check func(int) error) (treeSnapshot, error) {
	f, e := s.open(false)
	if e != nil {
		return treeSnapshot{}, e
	}
	defer f.Close()
	return inspectTarget(f, s.full, true, recursive, source, check)
}

func (s treeSlot) copySource(w workspace, root, name string, recursive bool, check func(int) error) (treeSnapshot, string, error) {
	parent, e := renameToken(s.parent)
	if e != nil {
		return treeSnapshot{}, "", e
	}
	t, e := s.snapshot(recursive, true, check)
	if e != nil {
		return treeSnapshot{}, "", e
	}
	version := t.artifact(w.scope, root, name, parent, recursive).SHA256
	return t, version, nil
}

func (g selectedRoot) previewCopyTree(w workspace, root string, raw json.RawMessage, check func() error) (any, any, error) {
	var q struct {
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
		Limit     *int   `json:"limit,omitempty"`
		Cursor    string `json:"cursor,omitempty"`
	}
	if tooltask.Decode(raw, &q) != nil || q.Limit != nil && *q.Limit < 1 {
		return nil, nil, tooltask.ErrInvalid
	}
	if !g.canReadTree(q.Recursive) {
		return nil, nil, tooltask.ErrDenied
	}
	s, e := g.projectTree(q.Path)
	if e != nil {
		return nil, nil, e
	}
	defer s.parent.Close()
	t, v, e := s.copySource(w, root, q.Path, q.Recursive, func(int) error { return check() })
	if e != nil {
		return nil, nil, e
	}
	limit, offset, end, e := t.page(q.Limit, q.Cursor, v)
	if e != nil {
		return nil, nil, e
	}
	result := map[string]any{"source": q.Path, "directory": treeSpec{q.Recursive, len(t.items)}, "expected_sha256": t.copyArtifact().SHA256, "resource_version": v, "bytes": t.bytes, "manifest": t.items[offset:end], "offset": offset, "limit": limit}
	if end < len(t.items) {
		q.Cursor = v + ":" + strconv.Itoa(end)
		return result, q, nil
	}
	return result, nil, nil
}

func (s treeSlot) createCopyEntry(dir bool) (*os.File, error) {
	if e := s.valid(); e != nil {
		return nil, e
	}
	kind := uint32(windows.FILE_NON_DIRECTORY_FILE)
	if dir {
		kind = windows.FILE_DIRECTORY_FILE
	}
	f, e := openPinned(s.parent, filepath.Base(s.full), windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE|windows.SYNCHRONIZE, windows.FILE_CREATE, kind)
	if e != nil {
		return nil, e
	}
	if _, e = identity(f, s.full); e != nil {
		_ = discardPinned(f)
		f.Close()
		return nil, e
	}
	return f, nil
}

func (s treeSlot) child(parent *os.File, rel string) treeSlot {
	return treeSlot{parent: parent, full: filepath.Join(s.full, path.Base(rel))}
}

type stagedTree struct {
	root    treeSlot
	handle  *os.File
	created []tooltask.ManifestEntry
}

// Only descend through recorded parents. Never unlink a new name, a
// replacement object, or a file whose contents have since changed.
func (st *stagedTree) discard() error {
	if len(st.created) == 0 {
		return discardPinned(st.handle)
	}
	next := 0
	var visit func(treeSlot, *os.File) error
	visit = func(slot treeSlot, f *os.File) error {
		item := st.created[next]
		next++
		if e := purgeVersion(f, slot.full, item); e != nil {
			return e
		}
		if item.Directory {
			for next < len(st.created) && path.Dir(st.created[next].Path) == item.Path {
				entry := st.created[next]
				child := slot.child(f, entry.Path)
				h, e := child.openTarget(!entry.Directory, true)
				if e != nil {
					return e
				}
				e = visit(child, h)
				h.Close()
				if e != nil {
					return e
				}
			}
		} else if e := checkTrashFile(f, tooltask.Artifact{Bytes: item.Bytes, SHA256: item.SHA256}, func() error { return nil }); e != nil {
			return e
		}
		return discardPinned(f)
	}
	return visit(st.root, st.handle)
}

func (st *stagedTree) fill(src treeSlot, source *os.File, plan []tooltask.ManifestEntry, prefix io.Reader, confirmed int, progress func(int) error) error {
	var visit func(treeSlot, *os.File, treeSlot, *os.File) error
	visit = func(from treeSlot, in *os.File, to treeSlot, out *os.File) error {
		index := len(st.created)
		item := plan[index]
		if e := matchTreeVersion(in, from.full, item, true); e != nil {
			return e
		}
		id, e := renameToken(out)
		acl := fileSecurity(out)
		if e != nil || acl == "" {
			return tooltask.ErrDenied
		}
		if !item.Directory {
			info, e := in.Stat()
			if e != nil || !info.Mode().IsRegular() || info.Size() != item.Bytes {
				return tooltask.ErrChanged
			}
			if e = discardPinned(out); e != nil {
				return e
			}
			spec := changeSpec{Digest: item.SHA256, Bytes: item.Bytes}
			var input io.Reader = in
			if index < confirmed {
				input = io.LimitReader(prefix, item.Bytes)
			}
			_, e = stageChange(nil, out, spec, input, func(tooltask.Progress) error { return progress(index) })
			if e != nil {
				return e
			}
			if e = setDiscard(out, 0); e != nil {
				return e
			}
		}
		item.Version = sumJSON([]string{id, acl})
		st.created = append(st.created, item)
		if e := progress(len(st.created)); e != nil {
			return e
		}
		for item.Directory && len(st.created) < len(plan) {
			entry := plan[len(st.created)]
			if path.Dir(entry.Path) != item.Path {
				break
			}
			childSrc, childDst := from.child(in, entry.Path), to.child(out, entry.Path)
			reader, e := childSrc.openTarget(!entry.Directory, false)
			if e != nil {
				return e
			}
			writer, e := childDst.createCopyEntry(entry.Directory)
			if e == nil {
				count := len(st.created)
				e = visit(childSrc, reader, childDst, writer)
				if e != nil && len(st.created) == count {
					_ = discardPinned(writer)
				}
				writer.Close()
			}
			reader.Close()
			if e != nil {
				return e
			}
		}
		return nil
	}
	return visit(src, source, st.root, st.handle)
}

// Newline-delimited JSON records allow a constant-sized, incremental
// proof of the entire verified prefix, including newly assigned file IDs.
func copyPrefix(items []tooltask.ManifestEntry) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, item := range items {
		_ = enc.Encode(item)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// The root is always staged on the destination volume, including cross-
// volume copies. Publication is one no-replace rename, never a merge.
func (a Access) copyTree(w workspace, req tooltask.Request, binary string, source, target selectedRoot, p changeSpec, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication) (err error) {
	if p.Batch != nil && p.Batch.Abort {
		return a.upload(w, req, binary, target, p, nil, nil, out, checkpoint, commit, j)
	}
	src, err := source.projectTree(p.Source)
	if err != nil {
		return err
	}
	defer src.parent.Close()
	dst, err := target.projectTree(p.Path)
	if err != nil {
		return err
	}
	defer dst.parent.Close()
	if (p.Batch == nil || !p.Batch.Probe) && !dst.absent() {
		return errExists
	}
	out.Progress = tooltask.Progress{Unit: "entries", Total: int64(p.Directory.Entries)}
	check := func(int) error { return checkpoint(out.Progress) }
	read := func() (treeSnapshot, error) {
		t, version, e := src.copySource(w, req.Resources[0], p.Source, p.Directory.Recursive, check)
		if e != nil {
			return t, e
		}
		if version != p.ResourceVersion || len(t.items) != p.Directory.Entries || t.copyArtifact().SHA256 != p.Expected {
			return t, tooltask.ErrChanged
		}
		return t, nil
	}
	t, err := read()
	if err != nil {
		return err
	}
	tree := &treePage{src: src, dst: dst, source: source, revision: w.revision, name: p.Source, snapshot: t, read: read}
	if p.Batch == nil {
		return a.publishTree(tree, p, nil, out, checkpoint, commit, j)
	}
	j.copyParent, err = renameToken(dst.parent)
	if err != nil {
		return err
	}
	tree.end = p.Batch.Offset + min(p.Batch.PageEntries, len(t.items)-p.Batch.Offset)
	return a.upload(w, req, binary, target, p, nil, tree, out, checkpoint, func(fn func() error) error {
		return commit(func() error {
			if src.valid() != nil || dst.valid() != nil {
				return tooltask.ErrChanged
			}
			if !dst.absent() {
				return errExists
			}
			return fn()
		})
	}, j)
}

func (a Access) publishTree(tree *treePage, p changeSpec, prefix io.Reader, out *tooltask.Outcome, checkpoint func(tooltask.Progress) error, commit func(func() error) error, j *publication) (err error) {
	src, dst, t := tree.src, tree.dst, tree.snapshot
	confirmed := int(out.Progress.Processed)
	check := func(int) error { return checkpoint(out.Progress) }
	temp := stagingPrefix + rand.Text()
	st := stagedTree{root: treeSlot{parent: dst.parent, full: filepath.Join(filepath.Dir(dst.full), temp)}}
	st.handle, err = st.root.createCopyEntry(true)
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			if st.discard() != nil {
				err = errRecovery
			}
			st.handle.Close()
		}
	}()
	r := publicationRecord{Temp: temp, Artifact: t.copyArtifact(), CopyStaging: true}
	if r.Parent, err = renameToken(dst.parent); err != nil {
		return err
	}
	if r.Output, err = renameToken(st.handle); err != nil {
		return err
	}
	h := sha256.New()
	encoder := json.NewEncoder(h)
	logged := 0
	f, err := src.open(false)
	if err != nil {
		return err
	}
	err = st.fill(src, f, t.items, prefix, confirmed, func(n int) error {
		out.Progress.Processed = int64(max(confirmed, n))
		if n > logged {
			if e := encoder.Encode(st.created[n-1]); e != nil {
				return e
			}
			r.CopyVersion = hex.EncodeToString(h.Sum(nil))
			if e := j.persist(r); e != nil {
				if stop := checkpoint(out.Progress); stop != nil {
					return stop
				}
				return e
			}
			logged = n
			j.event("tree_copy_entry")
			if !st.created[n-1].Directory {
				j.event("tree_copy_file")
			}
		}
		return checkpoint(out.Progress)
	})
	f.Close()
	if err != nil {
		return err
	}
	if len(st.created) != len(t.items) {
		return tooltask.ErrChanged
	}
	if _, err = tree.read(); err != nil {
		return err
	}
	verified, err := scanTree(st.handle, st.root.full, p.Directory.Recursive, check)
	if err != nil {
		return err
	}
	artifact := verified.copyArtifact()
	if !slices.Equal(verified.items, st.created) || artifact.SHA256 != p.Expected {
		return tooltask.ErrChanged
	}
	j.copyVersion = copyPrefix(verified.items)
	err = commit(func() error {
		if src.valid() != nil || dst.valid() != nil || st.root.valid() != nil {
			return tooltask.ErrChanged
		}
		if _, e := identity(st.handle, st.root.full); e != nil {
			return e
		}
		if !dst.absent() {
			return errExists
		}
		if e := j.prepare(dst.parent, nil, st.handle, temp, artifact); e != nil {
			return e
		}
		if e := renameExclusive(dst.parent, st.handle, filepath.Base(dst.full)); e != nil {
			return e
		}
		published = true
		j.event("tree_copy_published")
		return nil
	})
	if err != nil {
		if published {
			st.handle.Close()
		}
		return err
	}
	st.handle.Close()
	after, e := dst.snapshot(p.Directory.Recursive, false, func(int) error { return a.checkRevision(j.ctx, tree.revision) })
	if e != nil || !slices.Equal(after.items, verified.items) {
		return errRecovery
	}
	out.Manifest = after.items
	out.Artifacts = []tooltask.Artifact{artifact}
	return nil
}

func (a Access) verifyCopyTree(ctx context.Context, w workspace, g selectedRoot, p changeSpec, r tooltask.Receipt) error {
	dst, e := g.projectTree(p.Path)
	if e != nil {
		return e
	}
	defer dst.parent.Close()
	t, e := dst.snapshot(p.Directory.Recursive, false, func(int) error { return a.checkRevision(ctx, w.revision) })
	if e != nil || len(t.items) != p.Directory.Entries || !slices.Equal(t.items, r.Manifest) || len(r.Artifacts) != 1 || r.Artifacts[0].SHA256 != p.Expected || r.Artifacts[0] != t.copyArtifact() {
		return tooltask.ErrChanged
	}
	return nil
}

func (a Access) recoverCopyTree(ctx context.Context, w workspace, svc tooltask.Service, job pluginhost.Job, req tooltask.Request, g selectedRoot, p changeSpec, r publicationRecord) {
	if !strings.HasPrefix(r.Temp, stagingPrefix) || !idPattern.MatchString(strings.TrimPrefix(r.Temp, stagingPrefix)) || r.CopyVersion == "" {
		return
	}
	dst, e := g.projectTree(p.Path)
	if e != nil {
		return
	}
	defer dst.parent.Close()
	if id, e := renameToken(dst.parent); e != nil || id != r.Parent {
		return
	}
	temp := treeSlot{parent: dst.parent, full: filepath.Join(filepath.Dir(dst.full), r.Temp)}
	published := temp.absent()
	current, other := temp, dst
	if published {
		if r.CopyStaging {
			return
		}
		current, other = dst, temp
	}
	if !other.absent() {
		return
	}
	f, e := current.open(!published)
	if e != nil {
		return
	}
	defer f.Close()
	t, e := scanTree(f, current.full, p.Directory.Recursive, func(int) error { return a.checkRevision(ctx, w.revision) })
	if e != nil || t.rootID != r.Output || copyPrefix(t.items) != r.CopyVersion || len(t.items) > p.Directory.Entries {
		return
	}
	if !r.CopyStaging && (len(t.items) != p.Directory.Entries || t.copyArtifact() != r.Artifact) {
		return
	}
	var reconcile func(bool) error
	// Assembly is disposable until prepare. A sealed final rename also
	// has to close or reopen the private prefix under the transfer lock.
	if p.Batch != nil && !r.CopyStaging {
		finish, release, err := a.lockRecoveryUpload(w, req, svc.Digest, g, p)
		if err != nil {
			return
		}
		defer release()
		reconcile = finish
	}
	unlock, e := a.lockChanges()
	if e != nil {
		return
	}
	cleanup := false
	_ = a.withRegistry(false, func(_ string, now registry) error {
		if ctx.Err() != nil || sumJSON(now) != w.revision || current.valid() != nil || !other.absent() {
			return errRecovery
		}
		if reconcile != nil {
			if e := reconcile(published); e != nil {
				return e
			}
		}
		n := int64(len(t.items))
		out := tooltask.Outcome{Progress: tooltask.Progress{Unit: "entries", Total: int64(p.Directory.Entries), Processed: n}}
		if published {
			out.Manifest = t.items
			out.Artifacts = []tooltask.Artifact{r.Artifact}
			raw, _ := json.Marshal(out)
			_, e := svc.Store.CompleteJob(ctx, job.ID, job.Revision, nil, raw)
			return e
		}
		out.ErrorCode = "not_published"
		raw, _ := json.Marshal(out)
		if _, e := svc.Store.FailJob(ctx, job.ID, job.Revision, raw); e != nil {
			return e
		}
		cleanup = true
		return nil
	})
	unlock()
	if cleanup {
		// Do not hold the grant lock while rechecking large files.
		st := stagedTree{root: temp, handle: f, created: t.items}
		_ = st.discard()
	}
}
