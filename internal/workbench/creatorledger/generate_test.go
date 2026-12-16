package creatorledger

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDraftRepairKeepsSavedTargets(t *testing.T) {
	req := DraftRequest{App: "bilibili", StationPersona: "private-station-role", Persona: "current-role", RequireAll: true, Comments: []ReplyTarget{{ID: "one", Text: "first-evidence"}, {ID: "two", Text: "second-evidence"}}}
	n := 0
	got, err := req.Generate(t.Context(), nil, nil, func(_ context.Context, purpose, policy string, msg []map[string]string) (string, error) {
		n++
		if strings.Contains(policy, "private-station-role") || !strings.Contains(policy, "current-role") {
			t.Fatal("crossed persona boundary")
		}
		if n == 1 {
			return `{"items":[{"id":"one","text":"a"}]}`, nil
		}
		if purpose != "creator_comment_draft_format_repair" || strings.Contains(msg[0]["content"], "first-evidence") || !strings.Contains(msg[0]["content"], "second-evidence") {
			t.Fatal(msg)
		}
		return `{"items":[{"id":"two","text":"b"}]}`, nil
	})
	if err != nil || len(got) != 2 || n != 2 || got[0].ID != "one" || got[1].ID != "two" {
		t.Fatal(got, err)
	}
	req.Comments[1].ID = "one"
	if _, err = req.Generate(t.Context(), nil, nil, nil); !errors.Is(err, ErrDraftMapping) {
		t.Fatal(err)
	}
}
