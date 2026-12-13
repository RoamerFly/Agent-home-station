package bilidesktop

import (
	"context"
	"errors"
)

// Only an explicitly enabled interactive session calls these methods.
// Manual browsing may fall back to a snapshot. Automation must fail closed.
func (l *Library) SyncVideos(ctx context.Context, mid, login string) ([]string, error) {
	result, err := l.execute(ctx, query{Action: "works", MID: mid, Revision: login, Cache: "sync", Kind: "video"})
	if err != nil {
		return nil, err
	}
	out := result.(map[string]any)
	if warn, _ := out["catalog_error"].(string); warn != "" {
		return nil, errors.New(warn)
	}
	var ids []string
	for _, w := range out["items"].([]work) {
		ids = append(ids, w.ID)
	}
	return ids, nil
}
func (l *Library) SyncComments(ctx context.Context, mid, login, id string) error {
	result, err := l.execute(ctx, query{Action: "comments", MID: mid, Revision: login, Work: id, Cache: "sync", Kind: "video", Page: 1, Size: 1})
	if err != nil {
		return err
	}
	if warn, _ := result.(map[string]any)["sync_warning"].(string); warn != "" && result.(map[string]any)["picture_warning"] != true {
		return errors.New(warn)
	}
	return nil
}
