package biliplatform

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecentThreadReceiptsRequireConsistentEvidence(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	write := func(name, raw string, age time.Duration) {
		t.Helper()
		path := filepath.Join(dir, name+".json")
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		at := now.Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	const common = `{"state":"accepted","account_mid":"45","kind":"video","bvid":"BV1DEMO00001","root":"12",`
	const reply = common + `"action":"reply","result":{"reply":{"content":{"message":"synthetic"},`
	read := func(ctx context.Context) []map[string]any {
		return RecentThreadReplies(ctx, dir, "45", "BV1DEMO00001", "12", now)
	}
	for name, fields := range map[string]string{"account": `"rpid":13,"mid":99`, "author": `"rpid":14,"member":{"mid":77}`, "floor": `"rpid":15,"root_str":"44"`, "conflict": `"rpid":16,"rpid_str":"17"`, "self": `"rpid":12`} {
		write(name, reply+fields+"}}}", time.Minute)
	}
	const valid = reply + `"rpid":9007199254740993,"root":12,"mid":45}}}`
	write("expired", valid, 25*time.Hour)
	write("trailing", valid+"{}", time.Minute)
	if got := read(t.Context()); len(got) != 0 {
		t.Fatal(got)
	}
	write("valid", valid, time.Minute)
	write("duplicate", valid, 2*time.Minute)
	if got := read(t.Context()); len(got) != 1 || got[0]["rpid"] != "9007199254740993" {
		t.Fatal(got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if len(read(ctx)) != 0 {
		t.Fatal("cancelled read returned rows")
	}
	write("delete", common+`"action":"delete"}`, 0)
	if len(read(t.Context())) != 0 {
		t.Fatal("legacy deletion resurrected reply")
	}
}
