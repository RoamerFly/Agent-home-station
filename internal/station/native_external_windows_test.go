package station

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/externalbridge/externaltest"
)

func TestStationExternal(t *testing.T) {
	root := os.Getenv("AHS_EXTERNAL_ROOT")
	if root == "" {
		t.Skip("requires external-tools preview")
	}
	service := externaltest.Start(t)
	approve := func(f *localHomeFixture, caller string) {
		t.Helper()
		row := workshopTestScope(t, f, "external-tools", "native_reader", caller)
		d := externalDecision{Caller: caller, Review: row.Review, Revision: row.Revision, Action: "inspect", File: service.File}
		code, b := f.request("POST", nativeExternalRoute+"/inspect", d, true)
		if code != 200 {
			t.Fatal(caller, code, b)
		}
		d.File, d.Action, d.Stamp, d.Selected = "", "approve", b["stamp"].(string), []string{"call:demo__echo"}
		if code, b = f.request("PUT", nativeExternalRoute, d, true); code != 200 {
			t.Fatal(caller, code, b)
		}
	}
	call := func(x companion.ToolAccess) {
		t.Helper()
		checkPublicListing(t, x, nativeExternalName, true)
		out, e := x.Call(t.Context(), nativeExternalName, []byte(`{"action":"call","id":"call:demo__echo","arguments":{"text":"你好"}}`))
		if e != nil || !strings.Contains(out, "echo-checked") {
			t.Fatal(out, e)
		}
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(root, "publictools")
	active := func() bool { return true }
	before := noticeToolSet(t, f, "prior", true)
	before.bindReaders(active)
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		t.Run(caller, func(t *testing.T) {
			approve(f, caller)
			var x *localToolSet
			if caller == "station" {
				checkPublicListing(t, before, nativeExternalName, false)
				x = noticeToolSet(t, f, "station-external", true)
			} else {
				x = creatorDirectoryTools(t, f, caller, caller+"-external")
			}
			x.bindReaders(active)
			call(x)
			if caller == "station" {
				readerDecision(t, f, "external-tools", caller, "disable")
				if x.ValidateGenerationSources(t.Context()) == nil {
					t.Fatal("revoked")
				}
			}
		})
	}
	t.Run("wechat", func(t *testing.T) {
		t.Setenv("AHS_NATIVE_PREVIEW_ROOT", root)
		testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, in companion.Input) {
			a.projectScope.read = nil
			a.projectScope.write = nil
			approve(f, "wechat")
			a.SetTrace(trace("fixture-room@chatroom", in.Sender, "group", time.Now().UTC()))
			checkPublicListing(t, a, nativeExternalName, false)
			a.SetTrace(trace(in.Sender, in.Sender, "owner", time.Now().UTC()))
			call(a)
		})
	})
}
