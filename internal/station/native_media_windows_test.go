package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/mediabridge/mediatest"
)

func stationMediaRoot(t *testing.T) string {
	t.Helper()
	base := os.Getenv("AHS_MEDIA_PREVIEW_ROOT")
	if base == "" {
		t.Skip("use the Windows project and media previews")
	}
	return base
}
func grantStationMedia(t *testing.T, f *localHomeFixture, data *mediatest.Fixture, callers ...string) {
	t.Helper()
	p := localProjectToolByID(t, f, "project-development")["native_project"].(map[string]any)
	if code, b := f.request("PUT", nativeProjectRoute, projectDecision{Action: "approve", Targets: callers, Review: p["review"].(string)}, true); code != 200 {
		t.Fatal(code, b)
	}
	code, v := f.request("POST", nativeMediaRoute+"/inspect", map[string]string{"source": data.Config}, true)
	raw, _ := json.Marshal(v)
	var r mediabridge.Review
	if code != 200 || json.Unmarshal(raw, &r) != nil || len(r.Services) != 3 || strings.Contains(string(raw), data.Key) {
		t.Fatal("review", code)
	}
	for _, caller := range callers {
		scope := workshopTestScope(t, f, mediaWorkshop.id, "native_media", caller)
		if scope.Review == "" {
			t.Fatal("missing review", caller)
		}
		a := r.Approval
		a.Image = caller == "station" || caller == "wechat"
		a.Audio = caller == "bilibili"
		a.Transcribe = caller == "douyin"
		d := workshopDecision{Action: "approve", Caller: caller, Review: scope.Review, Media: a}
		if code, b := f.request("PUT", nativeMediaRoute, d, true); code != 200 {
			t.Fatal(caller, code, b)
		}
	}
}
func callStationMedia(t *testing.T, x companion.ToolAccess, dir, name, caller string, data *mediatest.Fixture) {
	t.Helper()
	if err := os.CopyFS(dir, os.DirFS(data.Project)); err != nil {
		t.Fatal(err)
	}
	args, want, denied := mediatest.Images, "图片样例", mediatest.Audio
	switch caller {
	case "bilibili":
		args, want, denied = mediatest.Audio, "听辨样例", mediatest.Images
	case "douyin":
		args, want = mediatest.Transcribe, "转写样例"
	}
	if _, e := x.Call(t.Context(), name, []byte(denied)); e == nil {
		t.Fatal("unapproved", caller)
	}
	out, e := x.Call(t.Context(), name, []byte(args))
	if e != nil || !strings.Contains(out, want) || strings.Contains(out, data.Key) {
		t.Fatal(caller, e)
	}
}
func TestStationMedia(t *testing.T) {
	base := stationMediaRoot(t)
	data := mediatest.Start(t)
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(base, "publictools")
	callers := []string{"station", "bilibili", "douyin"}
	grantStationMedia(t, f, data, callers...)
	for _, caller := range callers {
		t.Run(caller, func(t *testing.T) {
			var x *localToolSet
			if caller == "station" {
				x = noticeToolSet(t, f, "media-main", true)
			} else {
				x = creatorDirectoryTools(t, f, caller, "media-"+caller)
			}
			x.bindNativeProject(func() bool { return true })
			checkPublicListing(t, x, nativeMediaName, true)
			g, e := x.fileGrant(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			callStationMedia(t, x, filepath.Join(g.Directory, "projects"), nativeMediaName, caller, data)
			if caller == "station" {
				row := workshopTestScope(t, f, mediaWorkshop.id, "native_media", caller)
				if !row.Active {
					t.Fatal("inactive")
				}
				if code, b := f.request("PUT", nativeMediaRoute, workshopDecision{Action: "disable", Caller: caller, Revision: row.Revision}, true); code != 200 {
					t.Fatal(code, b)
				}
				if x.ValidateGenerationSources(t.Context()) == nil {
					t.Fatal("revoked grant")
				}
			}
		})
	}
}
func TestStationWechatMedia(t *testing.T) {
	t.Setenv("AHS_NATIVE_PREVIEW_ROOT", stationMediaRoot(t))
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, in companion.Input) {
		a.projectScope.write = nil
		data := mediatest.Start(t)
		grantStationMedia(t, f, data, "wechat")
		name := wechatFilePrefix + "media"
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace("fixture-room@chatroom", in.Sender, "media-group", time.Now().UTC()))
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace(in.Sender, in.Sender, "media-owner", time.Now().UTC()))
		checkPublicListing(t, a, name, true)
		if _, e := a.Call(t.Context(), wechatFilePrefix+"status", []byte("{}")); e != nil {
			t.Fatal(e)
		}
		g, e := a.wechatFiles(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		callStationMedia(t, a, g.dir, name, "wechat", data)
	})
}
