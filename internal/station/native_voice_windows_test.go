package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/voicebridge"
)

func voicePreview(t *testing.T) string {
	t.Helper()
	root := os.Getenv("AHS_VOICE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("use project-development, station-speech and synthetic registration")
	}
	return root
}
func grantVoice(t *testing.T, f *localHomeFixture, callers ...string) {
	t.Helper()
	allowProductWrite(t, f, callers...)
	code, info := f.request("POST", nativeVoiceRoute+"/inspect", map[string]string{"source": filepath.Join(voicePreview(t), "合成测试", "mine.json")}, true)
	data, _ := json.Marshal(info)
	var r voicebridge.Review
	if code != 200 || json.Unmarshal(data, &r) != nil || len(r.Voices) != 2 {
		t.Fatal("inspect", code)
	}
	r.Approval.IDs = "demo"
	for _, caller := range callers {
		scope := workshopTestScope(t, f, voiceWorkshop.id, "native_voice", caller)
		if scope.Review == "" {
			t.Fatal("no approval", caller)
		}
		d := workshopDecision{Action: "approve", Caller: caller, Review: scope.Review, Voice: r.Approval}
		if code, b := f.request("PUT", nativeVoiceRoute, d, true); code != 200 {
			t.Fatal(caller, code, b)
		}
	}
}
func verifyVoice(t *testing.T, x companion.ToolAccess, dir, name string) {
	t.Helper()
	const args = `{"text":"语音测试","voice_id":"demo","speed":1.25,"output":"合成.wav"}`
	if _, e := x.Call(t.Context(), name, []byte(strings.Replace(args, "demo", "private-voice", 1))); e == nil {
		t.Fatal("unapproved voice")
	}
	out, e := x.Call(t.Context(), name, []byte(args))
	if e != nil || !strings.Contains(out, "speech_job_id") || !strings.Contains(out, "task_id") {
		t.Fatal("voice", e, out)
	}
	if st, e := os.Stat(filepath.Join(dir, "合成.wav")); e != nil || st.Size() <= 44 {
		t.Fatal("product", e)
	}
}
func TestStationRegisteredVoice(t *testing.T) {
	base := voicePreview(t)
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(base, "publictools")
	grantVoice(t, f, "station", "bilibili", "douyin")
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		var x *localToolSet
		if caller == "station" {
			x = noticeToolSet(t, f, "voice-main", true)
		} else {
			x = creatorDirectoryTools(t, f, caller, "voice-"+caller)
		}
		x.bindNativeProject(func() bool { return true })
		checkPublicListing(t, x, nativeVoiceName, true)
		checkPublicListing(t, x, nativeTranscriptName, false)

		grant, e := x.fileGrant(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		verifyVoice(t, x, filepath.Join(grant.Directory, "projects"), nativeVoiceName)
		if caller != "station" {
			continue
		}
		row := workshopTestScope(t, f, voiceWorkshop.id, "native_voice", caller)
		if code, b := f.request("PUT", nativeVoiceRoute, workshopDecision{Action: "disable", Caller: caller, Revision: row.Revision}, true); code != 200 {
			t.Fatal(code, b)
		}
		if x.ValidateGenerationSources(t.Context()) == nil {
			t.Fatal("revoked speech")
		}
	}
}
func TestStationWechatRegisteredVoice(t *testing.T) {
	t.Setenv("AHS_NATIVE_PREVIEW_ROOT", voicePreview(t))
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, in companion.Input) {
		grantVoice(t, f, "wechat")
		name := wechatFilePrefix + "voice"
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace("fixture-room@chatroom", in.Sender, "voice-group", time.Now().UTC()))
		checkPublicListing(t, a, name, false)
		a.SetTrace(trace(in.Sender, in.Sender, "voice-owner", time.Now().UTC()))
		checkPublicListing(t, a, name, true)
		if _, e := a.Call(t.Context(), wechatFilePrefix+"status", []byte("{}")); e != nil {
			t.Fatal(e)
		}
		g, e := a.wechatFiles(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		verifyVoice(t, a, g.dir, name)
	})
}
