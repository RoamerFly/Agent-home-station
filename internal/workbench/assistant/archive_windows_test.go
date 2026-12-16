package assistant

import (
	"context"
	"errors"
	"strconv"
	"testing"
)

func TestArchiveLegacyScopeAndPaging(t *testing.T) {
	ctx := t.Context()
	lib := chatFixture{}
	s := &reviewer{New(t.TempDir(), "bilibili"), lib, ctx}
	var tasks []generation
	for i := range 22 {
		rev := strconv.Itoa(i)
		login := "r1"
		if i == 21 {
			login = "old"
		}
		id := chatScope(s.app, "101", login, "independent", rev, chatPin{}, true)
		lines := make([]chatLine, 52)
		for j := range lines {
			lines[j].Text = strconv.Itoa(j)
		}
		if err := s.record("chat-"+id+".bin", &lines, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		g := generation{Application: s.app, Target: Target{Account: "101", Scope: "chat"}, Source: "independent", Revision: rev, State: "generated"}
		if i == 1 {
			g.ChatSession = id
			g.ChatCache = true
		}
		tasks = append(tasks, g, g)
	}
	if err := s.record("generations.bin", &tasks, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	q := archiveRequest{Account: "101", Login: "r1"}
	page, err := s.archive(ctx, lib, q)
	if err != nil || len(page.Sessions) != 20 || page.Next == "" || !page.Sessions[0].Cache {
		t.Fatalf("first page %d %v", len(page.Sessions), err)
	}
	q.After = page.Next
	more, err := s.archive(ctx, lib, q)
	if err != nil || len(more.Sessions) != 1 || more.Next != "" || more.Sessions[0].ID == q.After {
		t.Fatalf("next page %v %v", more, err)
	}
	q.After = ""
	q.Session = page.Sessions[0].ID
	recent, err := s.archive(ctx, lib, q)
	if err != nil || len(recent.Items) != 50 || recent.Items[0].Text != "2" || recent.Cursor != 2 {
		t.Fatalf("recent %d %v", len(recent.Items), err)
	}
	q.Cursor = recent.Cursor
	earlier, err := s.archive(ctx, lib, q)
	if err != nil || len(earlier.Items) != 2 || earlier.Items[0].Text != "0" || earlier.Cursor != 0 {
		t.Fatalf("earlier %d %v", len(earlier.Items), err)
	}
	q.Cursor = 1
	if _, err = s.archive(ctx, lib, q); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	q.Cursor = 0
	q.Session = chatScope(s.app, "101", "old", "independent", "21", chatPin{}, true)
	if _, err = s.archive(ctx, lib, q); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	q.Login = "old"
	if _, err = s.archive(ctx, lib, q); !errors.Is(err, errChatChanged) {
		t.Fatal(err)
	}
}

type draftFixture struct{ chatFixture }

func (draftFixture) CachedCommentIDs(_ context.Context, _, _ string, add func(string, string)) error {
	add("BV1DEMO00001", "100")
	return nil
}
func TestSavedDraftsIndexLegacyAndAccount(t *testing.T) {
	lib := draftFixture{}
	ctx := t.Context()
	s := &reviewer{New(t.TempDir(), "bilibili"), lib, ctx}
	s.ActiveAccount = func() (string, error) { return "101", nil }
	target := Target{Account: "101", Scope: "account", Work: "BV1DEMO00001", ID: "100"}
	old := Draft{Text: "legacy"}
	if err := s.record("draft-"+target.digest()+".bin", &old, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	for i := range 21 {
		target.ID = strconv.Itoa(i + 1)
		text := target.ID
		if i == 20 {
			text = ""
		}
		if _, err := s.draft(target, &Draft{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.draft(Target{Scope: "demo", Work: target.Work, ID: "101"}, &Draft{Text: "offline"}); err != nil {
		t.Fatal(err)
	}
	page, err := s.savedDrafts(ctx, lib, "101", "r1", "")
	if err != nil || len(page.Items) != 20 || page.Next == "" {
		t.Fatalf("first %d %v", len(page.Items), err)
	}
	more, err := s.savedDrafts(ctx, lib, "101", "r1", page.Next)
	if err != nil || len(more.Items) != 1 || more.Next != "" {
		t.Fatalf("next %v %v", more, err)
	}
	seen := map[string]bool{}
	for _, item := range append(page.Items, more.Items...) {
		if item.Text == "" || seen[item.Text] || item.Target.Account != "101" {
			t.Fatal(item)
		}
		seen[item.Text] = true
	}
	if !seen["legacy"] {
		t.Fatal("legacy comment missing")
	}
	if _, err = s.savedDrafts(ctx, lib, "101", "old", ""); err == nil {
		t.Fatal("old login")
	}
	if _, err = s.savedDrafts(ctx, lib, "202", "r1", ""); err == nil {
		t.Fatal("wrong account")
	}
}
