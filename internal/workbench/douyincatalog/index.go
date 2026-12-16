// Package douyincatalog handles account-bound creator works, without opening a browser.
package douyincatalog

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"sync"
	"time"

	douyinapp "wechat-bot/connected-apps/douyin/adapter"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
)

const (
	maxEntries = 1000
	lifetime   = 20 * time.Minute
)

type Snapshot struct {
	Work                       stationbrowser.DouyinCreatorWork
	Request                    stationbrowser.DouyinCreatorWorksRequest
	Account, PageKey, ImageKey string
	ImageCount                 int
	Captured                   time.Time
}

type entry struct {
	Snapshot
	key [32]byte
}

type Index struct {
	mu                                     sync.Mutex
	items                                  map[string]entry
	profileAccount, platformAccount, grant string
}

// Add reuses handles only on a fresh observation of identical evidence.
// The index is scoped to a single login and grant. Signed URLs stay in the browser response.
func (i *Index) Add(profileAccount, grant string, request stationbrowser.DouyinCreatorWorksRequest, page stationbrowser.DouyinCreatorWorksPage, rows []stationbrowser.DouyinCreatorWork, now time.Time) ([]string, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if page.Account == "" || page.PageKey == "" || i.items != nil && i.profileAccount == profileAccount && i.platformAccount != page.Account {
		clear(i.items)
		return nil, apphost.ErrObservationWebSnapshotChanged
	}
	if len(rows) > maxEntries {
		return nil, apphost.ErrObservationAccountWorksResponseSize
	}
	if i.items == nil || i.profileAccount != profileAccount || i.grant != grant {
		i.items = map[string]entry{}
		i.profileAccount, i.platformAccount, i.grant = profileAccount, page.Account, grant
	}
	known := make(map[[32]byte]string, len(i.items))
	for id, item := range i.items {
		if now.Sub(item.Captured) >= lifetime {
			delete(i.items, id)
			continue
		}
		known[item.key] = id
	}
	fresh := make(map[string]entry, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		snap := Snapshot{Request: request, Account: page.Account, PageKey: page.PageKey, ImageKey: ImageFingerprint(row), ImageCount: len(row.Images)}
		row.Images, row.LivePhotos, row.CoverURLs = nil, nil, nil
		snap.Work = row
		raw, err := json.Marshal(snap)
		if err != nil {
			return nil, err
		}
		key := sha256.Sum256(raw)
		id := known[key]
		if id == "" {
			var token [16]byte
			if _, err := rand.Read(token[:]); err != nil {
				return nil, err
			}
			id = douyinapp.WebCreatorWorkPrefix + hex.EncodeToString(token[:])
			known[key] = id
		}
		snap.Captured = now
		fresh[id] = entry{snap, key}
		ids = append(ids, id)
	}
	// Evict only if distinct works overflow. Never evict a handle returned by this batch.
	for id := range fresh {
		delete(i.items, id)
	}
	if count := len(i.items) + len(fresh) - maxEntries; count > 0 {
		old := make([]string, 0, len(i.items))
		for id := range i.items {
			old = append(old, id)
		}
		sort.Slice(old, func(a, b int) bool { return i.items[old[a]].Captured.Before(i.items[old[b]].Captured) })
		for _, id := range old[:count] {
			delete(i.items, id)
		}
	}
	for id, item := range fresh {
		i.items[id] = item
	}
	return ids, nil
}

func (i *Index) Get(id, grant string) (Snapshot, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	row, ok := i.items[id]
	if !ok || grant != i.grant || time.Since(row.Captured) >= lifetime {
		return Snapshot{}, false
	}
	return row.Snapshot, true
}

func HasImages(work stationbrowser.DouyinCreatorWork) bool {
	return !work.Video && !work.Reviewing && work.Visibility == "公开" && len(work.Images) > 0
}

func ImageFingerprint(work stationbrowser.DouyinCreatorWork) string {
	if !HasImages(work) {
		return ""
	}
	keys := make([]string, 0, len(work.Images))
	for _, raw := range work.Images {
		key := stationbrowser.CreatorImageKey(raw)
		if key == "" {
			return ""
		}
		keys = append(keys, key)
	}
	// Match the existing work-memory checkpoint encoding.
	data, _ := json.Marshal([]any{keys})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func CurrentImageURLs(snapshot Snapshot, page stationbrowser.DouyinCreatorWorksPage) ([]string, error) {
	if snapshot.ImageKey == "" || page.Account != snapshot.Account || page.PageKey != snapshot.PageKey {
		return nil, apphost.ErrObservationImagesSourceChanged
	}
	for _, work := range page.Works {
		if work.ID == snapshot.Work.ID && ImageFingerprint(work) == snapshot.ImageKey {
			return work.Images, nil
		}
	}
	return nil, apphost.ErrObservationImagesSourceChanged
}
