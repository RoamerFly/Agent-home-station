package douyindesktop

import (
	"errors"
	"strings"
	"testing"
	"wechat-bot/internal/workbench/douyincoord"
)

func TestDesktopHistoryOnlyReadsPrivateCurrentCatalog(t *testing.T) {
	l, q := interactionFixture(t)
	owner := l.session.Account
	name := "interactions-" + cacheName(owner+"/"+q.Work)
	private := interactionBook{
		"101": {Current: interactionReceipt{Version: "old", Like: "unliked"}},
		"102": {Current: interactionReceipt{Version: "checked", Like: "unliked"}, CheckedOnly: true},
		"103": {Current: interactionReceipt{Version: "incomplete", Reply: "accepted", ReplyID: "88"}},
		"104": {Current: interactionReceipt{Version: "prior", Reply: "accepted", ReplyID: "89"}, Sent: map[string]string{strings.Repeat("b", 64): "89"}},
		"105": {Current: interactionReceipt{Version: "pending", Reply: "uncertain"}},
	}
	if e := l.save(name, private); e != nil {
		t.Fatal(e)
	}
	if e := l.save("interactions-"+cacheName("other/"+q.Work), interactionBook{"111": private["101"]}); e != nil {
		t.Fatal(e)
	}
	ctx := t.Context()
	in := request{Revision: q.Revision, Action: "history"}
	read := func() douyincoord.Report {
		v, e := lockedAction(ctx, l, in)
		if e != nil {
			t.Fatal(e)
		}
		return v.(douyincoord.Report)
	}
	p := read()
	if p.Changed != 3 || p.Unverified != 1 || p.Pending != 1 || !p.PartialCatalog {
		t.Fatal(p)
	}
	in.Confirm, in.Version = true, p.Version
	private["106"] = private["101"]
	if e := l.save(name, private); e != nil {
		t.Fatal(e)
	}
	if _, e := lockedAction(ctx, l, in); e == nil {
		t.Fatal("source change ignored")
	}
	in.Confirm, in.Version = false, ""
	p = read()
	in.Confirm, in.Version = true, p.Version
	read()
	b, e := l.coord.Read(owner, q.Work)
	if e != nil || len(b) != 4 || !b["101"].ManualUnlike || b["104"].ReplyID != "89" || b["105"].Reply != "uncertain" {
		t.Fatal(b, e)
	}
	l.session.Comments = false
	if _, e := lockedAction(ctx, l, in); !errors.Is(e, errSession) {
		t.Fatal("grant missing", e)
	}
}
