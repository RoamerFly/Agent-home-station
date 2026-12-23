package station

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
	"wechat-bot/internal/mcptools"
)

// Process-local owner diagnostics. No parameters, model input, account handles,
// paths, output text or provider errors are retained. Token charges belong to
// model receipts and cannot be derived from the output byte count.
type toolActivity struct {
	mu    sync.Mutex
	owner string
	known map[string]bool
	rows  map[[2]string]toolCallCount
}
type toolCallCount struct {
	App          string    `json:"app"`
	Name         string    `json:"name"`
	Calls        int       `json:"calls"`
	Failed       int       `json:"failed"`
	Bytes        int64     `json:"bytes"`
	Milliseconds int64     `json:"milliseconds"`
	Last         time.Time `json:"last"`
	Result       string    `json:"result"`
}

func (a *toolActivity) observe(owner string, tools []mcptools.Tool) {
	if owner == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if owner != a.owner {
		a.owner = owner
		a.rows = make(map[[2]string]toolCallCount)
		a.known = make(map[string]bool)
	}
	for _, v := range tools {
		a.known[v.Name] = true
	}
}
func (a *toolActivity) record(owner, app, name string, elapsed time.Duration, size int, err error) {
	if owner == "" || name == "" || len(name) > 96 {
		return
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-') {
			return
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if owner != a.owner || !a.known[name] {
		return
	}
	key := [2]string{app, name}
	row := a.rows[key]
	row.App, row.Name = app, name
	row.Calls++
	row.Bytes += int64(size)
	row.Milliseconds += elapsed.Milliseconds()
	row.Last = time.Now().UTC()
	row.Result = "returned"
	if err != nil {
		row.Failed++
		row.Result = "failed"
		if errors.Is(err, context.Canceled) {
			row.Result = "cancelled"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			row.Result = "timeout"
		}
	}
	a.rows[key] = row
}
func (a *toolActivity) snapshot(owner string) []toolCallCount {
	a.mu.Lock()
	defer a.mu.Unlock()
	if owner == "" || a.owner != owner {
		return nil
	}
	rows := make([]toolCallCount, 0, len(a.rows))
	for _, v := range a.rows {
		rows = append(rows, v)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Last.After(rows[j].Last) })
	return rows
}
