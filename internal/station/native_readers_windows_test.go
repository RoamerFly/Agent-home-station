package station

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
)

func readerDecision(t *testing.T, f *localHomeFixture, id, caller, action string) {
	t.Helper()
	scope := workshopTestScope(t, f, id, "native_reader", caller)
	d := workshopDecision{Action: action, Caller: caller, Revision: scope.Revision}
	if action == "approve" {
		d.Review = scope.Review
	}
	if code, msg := f.request("PUT", "/api/local/project-tools/"+id+"/native", d, true); code != 200 {
		t.Fatal(code, msg, scope)
	}
}
func checkPublicListing(t *testing.T, x companion.ToolAccess, name string, want bool) {
	t.Helper()
	rows, e := x.List(t.Context())
	if e != nil || slices.ContainsFunc(rows, func(v mcptools.Tool) bool { return v.Name == name }) != want {
		t.Fatal("unexpected visibility", name, want, e)
	}
}
func TestStationPublicReaders(t *testing.T) {
	base := os.Getenv("AHS_PUBLIC_PREVIEW_ROOT")
	if base == "" {
		t.Skip("use the public tools preview")
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(base, "publictools")
	active := func() bool { return true }
	before := noticeToolSet(t, f, "before-public", true)
	before.bindReaders(active)
	readerDecision(t, f, "share-reader", "station", "approve")
	checkPublicListing(t, before, nativeShareName, false)
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		var x *localToolSet
		if caller == "station" {
			x = noticeToolSet(t, f, "station-share", true)
		} else {
			prior := creatorDirectoryTools(t, f, caller, caller+"-prior")
			prior.bindReaders(active)
			checkPublicListing(t, prior, nativeShareName, false)
			readerDecision(t, f, "web-search", caller, "approve")
			x = creatorDirectoryTools(t, f, caller, caller+"-web")
		}
		x.bindReaders(active)
		checkPublicListing(t, x, nativeShareName, caller == "station")
		checkPublicListing(t, x, nativeWebName, caller != "station")
		if caller == "station" {
			out, e := x.Call(t.Context(), nativeShareName, []byte(`{"url":"https://channels.weixin.qq.com/test"}`))
			if e != nil || !strings.Contains(out, "wechat_channels_requires_wechat") {
				t.Fatal(e, out)
			}
			readerDecision(t, f, "share-reader", caller, "disable")
			if x.ValidateGenerationSources(t.Context()) == nil {
				t.Fatal("revoked turn")
			}
		}
	}
}

func TestStationWechatPublicReaders(t *testing.T) {
	base := os.Getenv("AHS_PUBLIC_PREVIEW_ROOT")
	if base == "" {
		t.Skip("use the public tools preview")
	}
	t.Setenv("AHS_NATIVE_PREVIEW_ROOT", base)
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, original companion.Input) {
		a.projectScope.read = nil
		a.projectScope.write = nil
		owner := original.Sender
		readerDecision(t, f, "share-reader", "wechat", "approve")
		checkPublicListing(t, a, nativeShareName, false)
		a.SetTrace(trace("fixture-room@chatroom", owner, "group-share", time.Now().UTC()))
		checkPublicListing(t, a, nativeShareName, false)
		a.SetTrace(trace(owner, owner, "owner-share", time.Now().UTC()))
		checkPublicListing(t, a, nativeShareName, true)
		out, e := a.Call(t.Context(), nativeShareName, []byte(`{"url":"https://channels.weixin.qq.com/test"}`))
		if e != nil || !strings.Contains(out, "wechat_channels_requires_wechat") {
			t.Fatal(e, out)
		}
		readerDecision(t, f, "share-reader", "wechat", "disable")
		if a.ValidateGenerationSources(t.Context()) == nil {
			t.Fatal("revoked grant")
		}
	})
}
