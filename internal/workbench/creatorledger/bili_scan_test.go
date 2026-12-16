package creatorledger

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestBiliScanResumes(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	db := scheduledLedger(t, dir)
	settings, err := SaveSettings(ctx, db, "owner", Settings{Likes: true}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var visited []string
	limit := errors.New("pause")
	paused := false
	ids := []string{"1", "2", "3", "4", "5", "6", "7", "8"}
	scanner := BiliScanner{
		Page: func(page, size int) ([]string, bool, error) {
			start := (page - 1) * size
			end := min(page*size, len(ids))
			return ids[start:end], end < len(ids), nil
		},
		Visit: func(id string) error {
			visited = append(visited, id)
			if id == "4" && paused {
				return limit
			}
			return nil
		},
		Paused: func() bool { return paused },
	}
	check := func(manual bool, wantErr error, want ...string) {
		t.Helper()
		visited = nil
		err := scanner.Scan(ctx, db, "owner", manual)
		if !errors.Is(err, wantErr) || !slices.Equal(visited, want) {
			t.Fatalf("visited %v want %v err %v", visited, want, err)
		}
	}
	check(false, nil, "1", "2")
	check(true, nil, ids...)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = scheduledLedger(t, dir)
	if pos, e := ReadBiliScan(ctx, db, "other", settings.Revision); e != nil || pos.Updated != 0 {
		t.Fatal(pos, e)
	}
	ids = append([]string{"new"}, ids...)
	paused = true
	check(false, limit, "new", "3", "4")
	if pos, e := ReadBiliScan(ctx, db, "owner", settings.Revision); e != nil || pos.NextWork != "4" || pos.Position != 5 {
		t.Fatal(pos, e)
	}
	paused = false
	check(false, nil, "new", "4", "5")
	check(false, nil, "new", "6", "7")
	check(false, nil, "new", "8")
	check(false, nil, "new", "1")
	settings.Likes = false
	if _, err := SaveSettings(ctx, db, "owner", settings, time.Now()); err != nil {
		t.Fatal(err)
	}
	check(false, nil)
	if saveBiliScan(ctx, db, "owner", settings.Revision, BiliScanPosition{Page: 2, Position: 1}) == nil {
		t.Fatal("stale cursor after revocation")
	}
}
