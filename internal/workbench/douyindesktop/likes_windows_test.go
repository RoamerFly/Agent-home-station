package douyindesktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sb "wechat-bot/internal/stationbrowser"
)

func TestDesktopBatchLikeSelection(t *testing.T) {
	l, q := interactionFixture(t)
	name := l.threadName(q.Work, "")
	var thread thread
	if err := l.read(name, &thread); err != nil {
		t.Fatal(err)
	}
	page := thread.Pages[""]
	page.Liked = map[string]bool{}
	bookName, book, e := l.interactions(q.Work)
	if e != nil {
		t.Fatal(e)
	}
	add := func(id, who, like string, checked, manual bool) {
		row := page.Items[0]
		row.ID = id
		page.Items = append(page.Items, row)
		page.Ownership[id] = who
		page.Authors[id] = "sec"
		book[id] = interactionRecord{Current: interactionReceipt{Like: like, Version: "version"}, CheckedOnly: checked, ManualUnlike: manual}
	}
	add("1", "self", "", false, false)
	add("2", "", "", false, false)
	add("3", "other", "unliked", false, false)
	add("4", "other", "liked", false, false)
	add("5", "other", "uncertain", false, false)
	add("6", "other", "unliked", true, false)
	add("7", "other", "unliked", true, true)
	add("8", "other", "", false, false)
	page.Liked["8"] = true
	thread.Pages[""] = page
	if l.save(name, thread) != nil || l.save(bookName, book) != nil {
		t.Fatal("save")
	}
	visible, e := l.withReceipts(q.Work, page)
	raw, _ := json.Marshal(visible)
	if e != nil || strings.Contains(string(raw), "ownership") || strings.Contains(string(raw), "sec") {
		t.Fatal("metadata exposed", e)
	}
	owner := l.session.Account
	set, skips, err := l.LikeReview(t.Context(), owner, q.Revision, q.Work)
	if err != nil || len(set.Items) != 2 || set.Items[1].ID != "6" || skips["self"] != 1 || skips["unknown"] != 1 || skips["manual"] != 2 || skips["liked"] != 2 || skips["pending"] != 1 {
		t.Fatal(set, skips, err)
	}
	if _, _, e = l.LikeReview(t.Context(), "other", q.Revision, q.Work); e == nil {
		t.Fatal("other account allowed")
	}
	if _, _, e = l.LikeReview(t.Context(), owner, "old", q.Work); e == nil {
		t.Fatal("old grant allowed")
	}
	for _, code := range []string{"comment_changed", "comment_unavailable", "already_applied"} {
		l.web.like = func(context.Context, string, sb.DouyinCommentLikeRequest, func() error) (sb.DouyinCommentLikeResult, error) {
			if code == "already_applied" {
				return sb.DouyinCommentLikeResult{State: sb.DouyinInteractionApplied, Code: code}, nil
			}
			return sb.DouyinCommentLikeResult{Code: code}, sb.ErrDouyinInteractionUnknown
		}
		state, e := l.SubmitReviewedLike(t.Context(), owner, q.Revision, q.Work, set.Items[0], func(context.Context) error { t.Fatal("unexpected submission"); return nil })
		if e != nil || state != "skipped" && code != "already_applied" || state != "already" && code == "already_applied" {
			t.Fatal(state, e)
		}
	}
	state, e := l.SubmitReviewedLike(t.Context(), owner, q.Revision, q.Work, set.Items[0], func(context.Context) error { t.Fatal("stale receipt"); return nil })
	if e != nil || state != "skipped" {
		t.Fatal(state, e)
	}
}

func TestDesktopManualUnlikeAfterCheck(t *testing.T) {
	l, q := interactionFixture(t)
	for _, action := range []string{"check-like", "like", "unlike", "check-like"} {
		q.Action = action
		v, e := lockedAction(t.Context(), l, q)
		if e != nil {
			t.Fatal(e)
		}
		q.Version = v.(interactionReceipt).Version
		set, skips, e := l.LikeReview(t.Context(), l.session.Account, q.Revision, q.Work)
		if e != nil {
			t.Fatal(e)
		}
		if action == "check-like" && len(set.Items) != 1 && skips["manual"] != 1 {
			t.Fatal(set, skips)
		}
	}
	_, skips, e := l.LikeReview(t.Context(), l.session.Account, q.Revision, q.Work)
	if e != nil || skips["manual"] != 1 {
		t.Fatal(skips, e)
	}
}
