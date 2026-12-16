package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/companion"
)

func asrRoot(t *testing.T) string {
	t.Helper()
	base := os.Getenv("AHS_ASR_PREVIEW_ROOT")
	if base == "" || os.Getenv("AHS_ASR_RESOURCES") == "" {
		t.Skip("requires audio.cpp, project preview and synthetic sample.wav")
	}
	return base
}
func grantSpeech(t *testing.T, f *localHomeFixture, synthesis bool, callers ...string) {
	t.Helper()
	route, field := nativeASRRoute, "native_asr"
	if synthesis {
		route, field = nativeTTSRoute, "native_tts"
		allowProductWrite(t, f, callers...)
	} else {
		p := localProjectToolByID(t, f, "project-development")["native_project"].(map[string]any)
		if code, b := f.request("PUT", nativeProjectRoute, projectDecision{Action: "approve", Targets: callers, Review: p["review"].(string)}, true); code != 200 {
			t.Fatal(code, b)
		}
	}
	code, info := f.request("POST", route+"/inspect", map[string]string{"source": os.Getenv("AHS_ASR_RESOURCES")}, true)
	if code != 200 {
		t.Fatal(code, info)
	}
	data, _ := json.Marshal(info)
	var a asrbridge.Approval
	if e := json.Unmarshal(data, &a); e != nil || a.ModelHash == "" {
		t.Fatal(e)
	}
	for _, caller := range callers {
		scope := workshopTestScope(t, f, asrWorkshop.id, field, caller)
		if scope.Review == "" {
			t.Fatal("no reader", caller)
		}
		d := workshopDecision{Action: "approve", Caller: caller, Review: scope.Review}
		if synthesis {
			d.TTS = a
		} else {
			d.ASR = a
		}
		if code, b := f.request("PUT", route, d, true); code != 200 {
			t.Fatal(caller, code, b)
		}
	}
}
func runTranscript(t *testing.T, x companion.ToolAccess, dir, name string) {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(asrRoot(t), "sample.wav"))
	if e != nil || os.WriteFile(filepath.Join(dir, "sample.wav"), raw, 0600) != nil {
		t.Fatal("sample")
	}
	out, e := x.Call(t.Context(), name, []byte(`{"path":"sample.wav","language":"zh"}`))
	if e != nil || !strings.Contains(out, "星期一") {
		t.Fatal(e, out)
	}
}
func TestStationTranscript(t *testing.T) {
	base := asrRoot(t)
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(base, "publictools")
	grantSpeech(t, f, false, "station", "bilibili", "douyin")
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		var x *localToolSet
		if caller == "station" {
			x = noticeToolSet(t, f, "asr-main", true)
		} else {
			x = creatorDirectoryTools(t, f, caller, "asr-"+caller)
		}
		x.bindNativeProject(func() bool { return true })
		checkPublicListing(t, x, nativeTranscriptName, true)
		if caller != "station" {
			continue
		}
		grant, e := x.fileGrant(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		runTranscript(t, x, filepath.Join(grant.Directory, "projects"), nativeTranscriptName)
		row := workshopTestScope(t, f, asrWorkshop.id, "native_asr", caller)
		if code, b := f.request("PUT", nativeASRRoute, workshopDecision{Action: "disable", Caller: caller, Revision: row.Revision}, true); code != 200 {
			t.Fatal(code, b)
		}
		if x.ValidateGenerationSources(t.Context()) == nil {
			t.Fatal("revoked grant")
		}
	}
}
func TestStationWechatTranscript(t *testing.T) {
	t.Setenv("AHS_NATIVE_PREVIEW_ROOT", asrRoot(t))
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, in companion.Input) {
		a.projectScope.write = nil
		grantSpeech(t, f, false, "wechat")
		name := wechatFilePrefix + "transcribe"
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace("fixture-room@chatroom", in.Sender, "asr-group", time.Now().UTC()))
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace(in.Sender, in.Sender, "asr-owner", time.Now().UTC()))
		checkPublicListing(t, a, name, true)
		if _, e := a.Call(t.Context(), wechatFilePrefix+"status", []byte("{}")); e != nil {
			t.Fatal(e)
		}
		g, e := a.wechatFiles(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		runTranscript(t, a, g.dir, name)
	})
}

func verifyLocalSpeech(t *testing.T, x companion.ToolAccess, dir, name string) {
	t.Helper()
	if _, e := x.Call(t.Context(), name, []byte(`{"text":"你好","output":"../outside.wav"}`)); e == nil {
		t.Fatal("traversal")
	}
	out, e := x.Call(t.Context(), name, []byte(`{"text":"你好。","output":"本机.wav"}`))
	if e != nil || !strings.Contains(out, "task_id") {
		t.Fatal(e, out)
	}
	if st, e := os.Stat(filepath.Join(dir, "本机.wav")); e != nil || st.Size() <= 44 {
		t.Fatal(e)
	}
}
func TestStationSpeechProduct(t *testing.T) {
	base := asrRoot(t)
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(base, "publictools")
	grantSpeech(t, f, true, "station", "bilibili", "douyin")
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		var x *localToolSet
		if caller == "station" {
			x = noticeToolSet(t, f, "tts-main", true)
		} else {
			x = creatorDirectoryTools(t, f, caller, "tts-"+caller)
		}
		x.bindNativeProject(func() bool { return true })
		checkPublicListing(t, x, nativeSpeechName, true)
		checkPublicListing(t, x, nativeTranscriptName, false)
		if caller != "station" {
			continue
		}
		grant, e := x.fileGrant(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		verifyLocalSpeech(t, x, filepath.Join(grant.Directory, "projects"), nativeSpeechName)
		row := workshopTestScope(t, f, ttsWorkshop.id, "native_tts", caller)
		if code, b := f.request("PUT", nativeTTSRoute, workshopDecision{Action: "disable", Caller: caller, Revision: row.Revision}, true); code != 200 {
			t.Fatal(code, b)
		}
		if x.ValidateGenerationSources(t.Context()) == nil {
			t.Fatal("revoked speech")
		}
	}
}
func TestStationWechatSpeechProduct(t *testing.T) {
	t.Setenv("AHS_NATIVE_PREVIEW_ROOT", asrRoot(t))
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, in companion.Input) {
		grantSpeech(t, f, true, "wechat")
		name := wechatFilePrefix + "synthesize"
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace("fixture-room@chatroom", in.Sender, "tts-group", time.Now().UTC()))
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace(in.Sender, in.Sender, "tts-owner", time.Now().UTC()))
		checkPublicListing(t, a, name, true)
		if _, e := a.Call(t.Context(), wechatFilePrefix+"status", []byte("{}")); e != nil {
			t.Fatal(e)
		}
		g, e := a.wechatFiles(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		verifyLocalSpeech(t, a, g.dir, name)
	})
}
