package douyincoord

import (
	"context"
	"errors"
	"testing"
)

func TestHistoryPreviewScopeAndPrecedence(t *testing.T) {
	s := New(t.TempDir())
	ctx := t.Context()
	guard := func() error { return nil }
	var first, second Archive
	first.Add("1", "2", State{Like: "liked", Reply: "accepted", ReplyID: "10"})
	first.Add("1", "3", State{Like: "uncertain"})
	first.Add("4", "5", State{Like: "liked"})
	second.Add("1", "2", State{Like: "unliked", ManualUnlike: true, Reply: "accepted", ReplyID: "11"})
	second.Add("1", "3", State{Like: "unliked", ManualUnlike: true})
	for _, test := range []struct {
		owner string
		a, b  Archive
	}{{"a", first, second}, {"b", second, first}} {
		merge := func(a Archive) Report {
			v, e := s.MergeArchive(ctx, test.owner, "desktop", a, false, "", guard)
			if e != nil {
				t.Fatal(e)
			}
			if _, e := s.MergeArchive(ctx, test.owner, "desktop", a, true, v.Version, guard); e != nil {
				t.Fatal(e)
			}
			return v
		}
		p := merge(test.a)
		if _, e := s.MergeArchive(ctx, test.owner, "desktop", test.a, true, p.Version, guard); e == nil {
			t.Fatal("unchanged confirmation after import")
		}
		merge(test.b)
		if out := merge(test.a); out.Changed != 0 {
			t.Fatal(out)
		}
		b, e := s.Read(test.owner, "1")
		if e != nil || !b["2"].ManualUnlike || b["2"].Like != "unliked" || b["2"].Reply != "uncertain" || b["2"].ReplyID != "" || b["3"].Like != "uncertain" || !b["3"].ManualUnlike {
			t.Fatal(e, b)
		}
	}
	var old Archive
	old.Add("1", "2", State{Like: "unliked", ManualUnlike: true, Reply: "accepted", ReplyID: "11"})
	p, e := s.MergeArchive(ctx, "fresh", "v1", old, false, "", guard)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range [][2]string{{"other", "v1"}, {"fresh", "v2"}} {
		if _, e := s.MergeArchive(ctx, v[0], v[1], old, true, p.Version, guard); e == nil {
			t.Fatal("scope changed")
		}
	}
	if _, e := s.MergeArchive(ctx, "fresh", "v1", old, true, p.Version, func() error { return context.Canceled }); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	lease, e := s.Acquire("fresh", "1")
	if e != nil {
		t.Fatal(e)
	}
	if lease.Get("2") != (State{}) {
		t.Fatal("preview mutated archive")
	}
	if e := lease.Put("2", State{Like: "liked"}); e != nil {
		t.Fatal(e)
	}
	lease.Close()
	if _, e := s.MergeArchive(ctx, "fresh", "v1", old, true, p.Version, guard); e == nil {
		t.Fatal("concurrent manual change")
	}
	p, e = s.MergeArchive(ctx, "fresh", "v1", old, false, "", guard)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.MergeArchive(ctx, "fresh", "v1", old, true, p.Version, guard); e != nil {
		t.Fatal(e)
	}
	got, e := s.Read("fresh", "1")
	if e != nil || got["2"].Like != "liked" || got["2"].ManualUnlike || got["2"].LegacyLike || got["2"].ReplyID != "11" {
		t.Fatal(e, got)
	}
}
