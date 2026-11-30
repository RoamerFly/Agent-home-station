package station

import (
	"testing"
)

func TestCreatorCommentReceiptKeepsFirstSeen(t *testing.T) {
	dir := t.TempDir()
	first := &biliWorkbench{dir: dir}
	known := map[string]any{"rpid_str": "12345"}
	if err := first.recordCreatorCommentReceipts(t.Context(), "42", "BV0000000001", map[string]any{"replies": []any{known}}); err != nil {
		t.Fatal(err)
	}
	afterRestart := &biliWorkbench{dir: dir}
	same := map[string]any{"rpid": "12345"}
	if err := afterRestart.recordCreatorCommentReceipts(t.Context(), "42", "BV0000000001", map[string]any{"replies": []any{same}}); err != nil {
		t.Fatal(err)
	}
	if known["first_observed_at"] == nil || known["first_observed_at"] != same["first_observed_at"] {
		t.Fatalf("first receipt was replaced across restart: %v %v", known, same)
	}
}

func TestCreatorReplyDraftsKeepVerifiedCommentIDs(t *testing.T) {
	allowed := map[string]bool{"123": true, "456": true}
	result, err := parseCreatorReplyDrafts(`[{"id":"123","text":"  回复内容  "}]`, allowed)
	if err != nil || len(result) != 1 || result[0] != (creatorReplyDraft{ID: "123", Text: "回复内容"}) {
		t.Fatalf("unexpected generated reply: %v %v", result, err)
	}
	for _, raw := range []string{
		`[{"id":"999","text":"假目标"}]`,
		`[{"id":"123","text":"一"},{"id":"123","text":"二"}]`,
		`[{"id":"456","text":"   "}]`,
	} {
		if _, err := parseCreatorReplyDrafts(raw, allowed); err == nil {
			t.Fatalf("unexpected reply draft accepted: %s", raw)
		}
	}
}
