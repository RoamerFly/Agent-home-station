package projecttask

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path"
	"strings"

	"wechat-bot/internal/tooltask"
)

// A directory cursor counts manifest entries, including the root and empty
// directories. Their byte positions alone cannot distinguish two batches.
type treeBatch struct {
	ID          string `json:"id"`
	PageEntries int    `json:"page_entries"`
	Offset      int    `json:"offset"`
	Prefix      string `json:"prefix_sha256,omitempty"`
	Probe       bool   `json:"probe,omitempty"`
	Abort       bool   `json:"abort,omitempty"`
}

func (b *treeBatch) valid(total int) bool {
	if !idPattern.MatchString(b.ID) || b.PageEntries < 1 || b.Offset < 0 || b.Offset >= total || b.Abort && b.Probe {
		return false
	}
	if b.Offset == 0 {
		return b.Prefix == ""
	}
	b.Prefix = strings.ToLower(b.Prefix)
	raw, err := hex.DecodeString(b.Prefix)
	return err == nil && len(raw) == sha256.Size
}

func (pos uploadPosition) processed(p changeSpec) int64 {
	if p.Batch != nil {
		return int64(pos.Entries)
	}
	return pos.Offset
}
func (pos uploadPosition) matches(p changeSpec) bool {
	if b := p.Batch; b != nil {
		return pos.Entries == b.Offset && pos.Manifest == b.Prefix
	}
	u := p.transferSpec()
	return pos.Offset == u.Offset && pos.Prefix == u.Prefix
}

type treePage struct {
	source   selectedRoot
	src, dst treeSlot
	name     string
	snapshot treeSnapshot
	end      int
	read     func() (treeSnapshot, error)
	revision string
}

func (t *treePage) matches(pos uploadPosition) bool {
	if pos.Entries < 0 || pos.Entries >= len(t.snapshot.items) {
		return false
	}
	if pos.Entries == 0 {
		return pos.Manifest == "" && pos.Offset == 0
	}
	items := t.snapshot.items[:pos.Entries]
	var size int64
	for _, item := range items {
		size += item.Bytes
	}
	return size == pos.Offset && copyPrefix(items) == pos.Manifest
}

// Only unnamed file contents enter the private spool, in manifest order.
// A final publish still walks the source by handle, checking identities,
// but takes the confirmed file bytes from the spool and verifies each hash.
func (t *treePage) appendTo(dst io.Writer, start int, check func() error, j *publication) (int64, error) {
	var size int64
	for _, item := range t.snapshot.items[start:t.end] {
		if e := check(); e != nil {
			return 0, e
		}
		if !item.Directory {
			if e := t.appendFile(dst, item, check, j); e != nil {
				return 0, e
			}
			size += item.Bytes
		}
	}
	return size, nil
}

func (t *treePage) appendFile(dst io.Writer, item tooltask.ManifestEntry, check func() error, j *publication) error {
	slot, e := t.source.projectTree(path.Join(t.name, item.Path))
	if e != nil {
		return e
	}
	defer slot.parent.Close()
	f, e := slot.openTarget(true, false)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = matchTreeVersion(f, slot.full, item, true); e != nil {
		return e
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() != item.Bytes {
		return tooltask.ErrChanged
	}
	h := sha256.New()
	out := io.MultiWriter(dst, h)
	for left := item.Bytes; left > 0; {
		if e = check(); e != nil {
			return e
		}
		n, e := io.CopyN(out, f, min(left, 1<<20))
		if e != nil {
			return e
		}
		left -= n
		j.event("append_chunk")
	}
	if hex.EncodeToString(h.Sum(nil)) != item.SHA256 {
		return tooltask.ErrChanged
	}
	return nil
}
