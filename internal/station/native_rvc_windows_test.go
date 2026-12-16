package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/rvcbridge"
)

func rvcPreview(t *testing.T) string {
	t.Helper()
	root := os.Getenv("AHS_RVC_PREVIEW_ROOT")
	if root == "" {
		t.Skip("use the RVC preview and synthetic backend")
	}
	return root
}
func grantRVC(t *testing.T, f *localHomeFixture, callers ...string) {
	t.Helper()
	allowProductWrite(t, f, callers...)
	code, info := f.request("POST", nativeRVCRoute+"/inspect", map[string]string{"source": filepath.Join(rvcPreview(t), "模型 目录", "rvc.json")}, true)
	data, _ := json.Marshal(info)
	var r rvcbridge.Review
	if code != 200 || json.Unmarshal(data, &r) != nil || len(r.Choices) != 3 {
		t.Fatal("inspect", code)
	}
	for _, caller := range callers {
		scope := workshopTestScope(t, f, rvcWorkshop.id, "native_rvc", caller)
		if scope.Review == "" {
			t.Fatal("no approval", caller)
		}
		a := r.Approval
		for _, v := range r.Choices {
			if caller == "bilibili" && v.ID == "demo" || caller != "bilibili" && v.Mode == "separate" {
				a.Selected = rvcbridge.Select([]rvcbridge.Choice{v})
			}
		}
		d := workshopDecision{Action: "approve", Caller: caller, Review: scope.Review, RVC: a}
		if code, b := f.request("PUT", nativeRVCRoute, d, true); code != 200 {
			t.Fatal(caller, code, b)
		}
	}
}
func verifyRVC(t *testing.T, x companion.ToolAccess, dir, name, caller string) {
	t.Helper()
	data, e := os.ReadFile(filepath.Join(rvcPreview(t), "模型 目录", "input.wav"))
	if e != nil || os.WriteFile(filepath.Join(dir, "输入.wav"), data, 0600) != nil {
		t.Fatal("input", dir)
	}
	convert := `{"mode":"convert","voice_id":"demo","path":"输入.wav","output":"换声.wav","pitch":-2}`
	separate := `{"mode":"separate","model":"MGM_MAIN_v4.pth","path":"输入.wav","output":"分轨","params":["batch_size=2"],"device":"cpu"}`
	args, denied, outputs := separate, convert, []string{"分轨-music.wav", "分轨-vocals.wav"}
	if caller == "bilibili" {
		args, denied, outputs = convert, separate, []string{"换声.wav"}
	}
	if _, e := x.Call(t.Context(), name, []byte(denied)); e == nil {
		t.Fatal("unapproved mode", caller)
	}
	out, e := x.Call(t.Context(), name, []byte(args))
	if e != nil || !strings.Contains(out, "rvc_job_id") || strings.Count(out, "task_id") != len(outputs) {
		t.Fatal(caller, e, out)
	}
	for _, file := range outputs {
		if st, e := os.Stat(filepath.Join(dir, file)); e != nil || st.Size() <= 44 {
			t.Fatal("product", e)
		}
	}
}
func TestStationRVC(t *testing.T) {
	base := rvcPreview(t)
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(base, "publictools")
	grantRVC(t, f, "station", "bilibili", "douyin")
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		var x *localToolSet
		if caller == "station" {
			x = noticeToolSet(t, f, "rvc-main", true)
		} else {
			x = creatorDirectoryTools(t, f, caller, "rvc-"+caller)
		}
		x.bindNativeProject(func() bool { return true })
		checkPublicListing(t, x, nativeRVCName, true)
		checkPublicListing(t, x, nativeTranscriptName, false)

		grant, e := x.fileGrant(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		verifyRVC(t, x, filepath.Join(grant.Directory, "projects"), nativeRVCName, caller)
		if caller != "station" {
			continue
		}
		row := workshopTestScope(t, f, rvcWorkshop.id, "native_rvc", caller)
		if code, b := f.request("PUT", nativeRVCRoute, workshopDecision{Action: "disable", Caller: caller, Revision: row.Revision}, true); code != 200 {
			t.Fatal(code, b)
		}
		if x.ValidateGenerationSources(t.Context()) == nil {
			t.Fatal("revoked speech")
		}
	}
}
func TestStationWechatRVC(t *testing.T) {
	t.Setenv("AHS_NATIVE_PREVIEW_ROOT", rvcPreview(t))
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, in companion.Input) {
		grantRVC(t, f, "wechat")
		name := wechatFilePrefix + "rvc"
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace("fixture-room@chatroom", in.Sender, "rvc-group", time.Now().UTC()))
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace(in.Sender, in.Sender, "rvc-owner", time.Now().UTC()))
		checkPublicListing(t, a, name, true)
		if _, e := a.Call(t.Context(), wechatFilePrefix+"status", []byte("{}")); e != nil {
			t.Fatal(e)
		}
		g, e := a.wechatFiles(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		verifyRVC(t, a, g.dir, name, "wechat")
	})
}
