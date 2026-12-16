package bilidesktop

import (
	"errors"
	"testing"
)

func TestCleanupPendingReview(t *testing.T) {
	l, a, f, log := cleanupFixture(t)
	ctx := t.Context()
	q := selectedCleanup(t, l, a, "201")
	f.mode = "lost"
	if _, e := l.removeSelected(ctx, a, q); !errors.Is(e, errCleanupUnknown) {
		t.Fatal(e)
	}
	_, e := l.cleanupState(ctx, a.MID, func(d *cleanupData) error {
		d.Receipts["block/303"] = cleanupReceipt{State: "unknown", UID: "303", Target: "202", Root: "202", Work: q.Work, At: 1}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	request := func(in cleanupInput) map[string]any {
		t.Helper()
		out, e := l.cleanupRequest(ctx, ctx, a, in)
		if e != nil {
			t.Fatal(e)
		}
		return object(out)
	}
	list := func(offset int) map[string]any {
		result := request(cleanupInput{Action: "pending", Size: 1, Offset: offset})
		if result["total"] != 2 || result["has_more"] != (offset == 0) {
			t.Fatal(result)
		}
		return result["items"].([]map[string]any)[0]
	}
	inspect := func(r map[string]any) cleanupInput {
		return cleanupInput{Action: "inspect", ID: str(r["id"]), Proof: str(r["proof"])}
	}
	first := inspect(list(0))
	row := object(request(first)["item"])
	if row["observed"] != "原评论仍可见" || row["state"] != "unknown" {
		t.Fatal(row)
	}
	stale := first
	stale.Action = "note"
	if _, err := l.cleanupRequest(ctx, ctx, a, stale); !errors.Is(err, errCleanup) {
		t.Fatal("stale ticket", err)
	}
	note := inspect(row)
	note.Action, note.Note = "note", "人工核对"
	request(note)
	f.removed["201"] = true
	row = object(request(inspect(list(0)))["item"])
	if row["observed"] != "本次未查到原评论楼层" || row["note"] != note.Note || row["state"] != "unknown" {
		t.Fatal(row)
	}
	if block := object(request(inspect(list(1)))["item"]); block["observed"] != "当前账号已拉黑该用户" || block["state"] != "unknown" {
		t.Fatal(block)
	}
	if len(*log) != 1 {
		t.Fatal("review changed platform", *log)
	}
	a.Revision = "different"
	if _, err := l.cleanupRequest(ctx, ctx, a, cleanupInput{Action: "pending"}); !errors.Is(err, errChanged) {
		t.Fatal(err)
	}
}
