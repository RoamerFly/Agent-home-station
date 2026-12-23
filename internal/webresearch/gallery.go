package webresearch

import (
	"encoding/json"
	"net/url"
	"sync"
	"time"
)

// Only public catalogue features are stored, never the query image or its signature.
type record struct {
	Item   Item      `json:"item"`
	Vector signature `json:"features"`
	Until  time.Time `json:"expires"`
}
type Gallery struct {
	Rows []record `json:"rows"`
}

var galleries = struct {
	sync.Mutex
	entries map[string]*Gallery
}{entries: make(map[string]*Gallery)}

func (e Engine) lookup(q Request) []Item {
	galleries.Lock()
	defer galleries.Unlock()
	g := e.Gallery
	if g == nil {
		g = galleries.entries[e.Scope]
	}
	if g == nil {
		return nil
	}
	var out []Item
	for _, row := range g.Rows {
		it := row.Item
		if time.Now().After(row.Until) || !valid(it.URL) || !valid(it.Image) || q.Mode == "products" && it.SKU == "" && it.Price == "" {
			continue
		}
		it.Sources = []string{"local_gallery"}
		it.Read = false
		it.Rendered = false
		it.Evidence = "cached_candidate"
		it.descriptor = &row.Vector
		out = append(out, it)
	}
	return out
}

func (e Engine) remember(items []Item) {
	if e.Gallery == nil && e.Scope == "" {
		return
	}
	galleries.Lock()
	defer galleries.Unlock()
	now := time.Now()
	g := e.Gallery
	ttl := 24 * time.Hour
	if g == nil {
		ttl = 10 * time.Minute
		for k, v := range galleries.entries {
			if len(v.Rows) == 0 || now.After(v.Rows[0].Until) {
				delete(galleries.entries, k)
			}
		}
		g = galleries.entries[e.Scope]
		if g == nil {
			if len(galleries.entries) >= 8 {
				var victim string
				for k, v := range galleries.entries {
					if victim == "" || v.Rows[0].Until.Before(galleries.entries[victim].Rows[0].Until) {
						victim = k
					}
				}
				delete(galleries.entries, victim)
			}
			g = &Gallery{}
			galleries.entries[e.Scope] = g
		}
	}
	seen := map[string]bool{}
	var rows []record
	add := func(r record) {
		key := r.Item.URL + "\n" + r.Item.Image
		if len(rows) >= 256 || seen[key] || r.Until.Before(now) {
			return
		}
		seen[key] = true
		rows = append(rows, r)
	}
	for _, it := range items {
		if it.descriptor == nil || contains(it.Sources, "page") {
			continue
		}
		img, err := url.Parse(it.Image)
		if err != nil || img.RawQuery != "" {
			continue
		}
		dest, err := url.Parse(it.URL)
		if err != nil || dest.RawQuery != "" && dest.RawQuery != "id="+it.SKU {
			continue
		}
		it.Size = ""
		it.Similarity = nil
		it.Summary = ""
		it.Title = clip(it.Title, 120)
		it.Sources = nil
		vector := *it.descriptor
		it.descriptor = nil
		if raw, _ := json.Marshal(it); len(raw) <= 2048 {
			add(record{it, vector, now.Add(ttl)})
		}
	}
	for _, r := range g.Rows {
		add(r)
	}
	g.Rows = rows
}
