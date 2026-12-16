package adapter

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/workbench/wechatcoord"
	"wechat-bot/internal/workspacefs"
)

// Only opaque IDs and checkpoint times are exposed. The client never supplies
// a directory name. A batch becomes historical only after a handoff.
type WorkerBatch struct {
	ID    string    `json:"id"`
	Saved time.Time `json:"saved"`
}

type WorkerHistory struct {
	Batches []WorkerBatch            `json:"batches"`
	Skipped int                      `json:"skipped,omitempty"`
	Account string                   `json:"-"`
	Page    bot.DeliveryEvidencePage `json:"-"`
}

func openPreviousQueue(queue *os.Root, name string) (*os.File, error) {
	if name == "" {
		return openQueueFile(queue)
	}
	sub, err := workspacefs.OpenExistingDirectory(queue, name)
	if err != nil {
		return nil, err
	}
	defer sub.Close()
	return openQueueFile(sub)
}

// ReadWorkerHistory lists the local worker's prior queues or projects one
// selected batch. It never acquires a sender, opens a journal or starts work.
func ReadWorkerHistory(ctx context.Context, runtimeDir, connectionID, batch, after string, limit int) (WorkerHistory, error) {
	h := WorkerHistory{Batches: []WorkerBatch{}}
	binding, err := wechatcoord.ReadBinding(runtimeDir)
	if err != nil {
		return h, apphost.ErrUnavailable
	}
	if binding.Epoch == "" {
		if batch != "" {
			return h, apphost.ErrNotFound
		}
		return h, nil
	}
	root, err := workspacefs.OpenPath(runtimeDir)
	if err != nil {
		return h, apphost.ErrUnavailable
	}
	defer root.Close()
	queue, err := workspacefs.OpenExistingDirectory(root, "queue")
	if errors.Is(err, os.ErrNotExist) && batch == "" {
		return h, nil
	}
	if err != nil {
		return h, apphost.ErrUnavailable
	}
	defer queue.Close()
	dir, err := queue.Open(".")
	if err != nil {
		return h, apphost.ErrUnavailable
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return h, apphost.ErrUnavailable
	}
	names := []string{""} // initial queue before the first handoff
	for _, entry := range entries {
		epoch, ok := strings.CutPrefix(entry.Name(), "login-")
		if ok && epoch != "" && epoch != binding.Epoch && wechatcoord.ValidEpoch(epoch) {
			names = append(names, entry.Name())
		}
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return h, err
		}
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(connectionID+"\x00"+binding.Digest+"\x00"+name)))
		if batch != "" && batch != key {
			continue
		}
		f, err := openPreviousQueue(queue, name)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				h.Skipped++
			}
			continue
		}
		account, err := checkpointAccount(f, connectionID)
		info, statErr := f.Stat()
		if err != nil || statErr != nil {
			f.Close()
			h.Skipped++
			continue
		}
		h.Account = account
		if batch != "" {
			defer f.Close()
			if _, err = f.Seek(0, io.SeekStart); err != nil {
				return h, apphost.ErrUnavailable
			}
			h.Page, err = bot.ReadDeliveryEvidencePageFrom(f, account, after, limit)
			if err != nil {
				return h, apphost.ErrUnavailable
			}
			return h, nil
		}
		f.Close()
		h.Batches = append(h.Batches, WorkerBatch{ID: key, Saved: info.ModTime().UTC()})
	}
	if batch != "" {
		return h, apphost.ErrNotFound
	}
	sort.SliceStable(h.Batches, func(i, j int) bool {
		a, b := h.Batches[i], h.Batches[j]
		if a.Saved.Equal(b.Saved) {
			return a.ID < b.ID
		}
		return a.Saved.After(b.Saved)
	})
	return h, nil
}
