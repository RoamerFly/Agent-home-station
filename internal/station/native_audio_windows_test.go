package station

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
)

func workshopTestScope(t *testing.T, f *localHomeFixture, id, field, caller string) workshopScope {
	t.Helper()
	var v workshopReview
	b, _ := json.Marshal(localProjectToolByID(t, f, id)[field])
	if string(b) == "null" || json.Unmarshal(b, &v) != nil {
		t.Fatal("missing workshop review")
	}
	for _, a := range append(v.Apps, v.workshopScope) {
		if a.Caller == caller {
			return a
		}
	}
	t.Fatal("unknown caller", caller)
	return workshopScope{}
}

func allowProductWrite(t *testing.T, f *localHomeFixture, callers ...string) {
	t.Helper()
	row := localProjectToolByID(t, f, projecttask.ID)["native_project"].(map[string]any)
	d := projectDecision{Action: "approve", Targets: callers, Review: row["review"].(string), Writes: map[string][]string{}}
	for _, caller := range callers {
		d.Writes[caller] = []string{"server_write"}
	}
	if code, b := f.request("PUT", nativeProjectRoute, d, true); code != 200 {
		t.Fatal(code, b)
	}
}

func allowAudioTool(t *testing.T, f *localHomeFixture, caller string) {
	t.Helper()
	scope := workshopTestScope(t, f, audioPackage, "native_audio", caller)
	if scope.Review == "" || scope.Active {
		t.Fatal("missing review", scope)
	}
	if code, b := f.request("PUT", nativeAudioRoute, workshopDecision{Action: "approve", Caller: caller, Review: scope.Review}, true); code != 200 {
		t.Fatal(code, b)
	}
}

func sampleAudio(t *testing.T, dir string) json.RawMessage {
	t.Helper()
	wav := make([]byte, 44+3200)
	copy(wav, "RIFF")
	copy(wav[8:], "WAVEfmt ")
	copy(wav[36:], "data")
	for at, n := range map[int]uint32{4: 3236, 16: 16, 20: 0x20001, 24: 8000, 28: 32000, 32: 0x100004, 40: 3200} {
		binary.LittleEndian.PutUint32(wav[at:], n)
	}
	binary.LittleEndian.PutUint16(wav[44+400*4:], 200)
	if e := os.WriteFile(filepath.Join(dir, "录音.wav"), wav, 0600); e != nil {
		t.Fatal(e)
	}
	return json.RawMessage(`{"path":"录音.wav","output":"结果.wav","start_seconds":0.05,"channels":"mono"}`)
}

func checkAudio(t *testing.T, dir, result string) {
	t.Helper()
	data, e := os.ReadFile(filepath.Join(dir, "结果.wav"))
	if e != nil || len(data) != 844 || binary.LittleEndian.Uint16(data[44:]) != 100 || !strings.Contains(result, "task_id") || !strings.Contains(result, "actual_duration_seconds") || strings.Contains(result, dir) {
		t.Fatal(e, len(data), result)
	}
}

func TestWorkspaceAudio(t *testing.T) {
	root := os.Getenv("AHS_NATIVE_PREVIEW_ROOT")
	if root == "" {
		t.Skip("extract audio-workshop and project-development previews")
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(root, "publictools")
	if workshopTestScope(t, f, audioPackage, "native_audio", "station").Review != "" {
		t.Fatal("project required")
	}
	callers := []string{"station", "bilibili", "douyin"}
	allowProductWrite(t, f, callers...)
	before := noticeToolSet(t, f, "before-audio", true)
	before.bindNativeProject(func() bool { return true })
	for _, caller := range callers {
		allowAudioTool(t, f, caller)
		var x *localToolSet
		if caller == "station" {
			x = noticeToolSet(t, f, "main-audio", true)
		} else {
			x = creatorDirectoryTools(t, f, caller, caller+"-audio")
		}
		x.bindNativeProject(func() bool { return true })
		tools, e := x.List(t.Context())
		if e != nil || !slices.ContainsFunc(tools, func(v mcptools.Tool) bool { return v.Name == nativeAudioName }) {
			t.Fatal("not listed", caller, e)
		}
		grant, e := x.fileGrant(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		dir := filepath.Join(grant.Directory, "projects")
		raw := sampleAudio(t, dir)
		if _, err := before.Call(t.Context(), nativeAudioName, raw); err == nil {
			t.Fatal("old turn")
		}
		result, e := x.Call(t.Context(), nativeAudioName, raw)
		if e != nil {
			t.Fatal(caller, e)
		}
		checkAudio(t, dir, result)
		if len(x.run.Operations) != 1 || x.run.Operations[0].Tool != nativeChangeName {
			t.Fatal("missing project change")
		}
	}
}

func TestWechatProjectAudio(t *testing.T) {
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, original companion.Input) {
		ctx := t.Context()
		owner := original.Sender
		allowProductWrite(t, f, "wechat")
		a.SetTrace(trace(owner, owner, "old-audio", time.Now().UTC()))
		allowAudioTool(t, f, "wechat")
		listed := func() bool {
			rows, e := a.List(ctx)
			if e != nil {
				t.Fatal(e)
			}
			return slices.ContainsFunc(rows, func(v mcptools.Tool) bool { return v.Name == wechatFilePrefix+"audio" })
		}
		if listed() {
			t.Fatal("old message")
		}
		a.SetTrace(trace("fixture-room@chatroom", owner, "group-audio", time.Now().UTC()))
		if listed() {
			t.Fatal("group")
		}
		a.SetTrace(trace(owner, owner, "owner-audio", time.Now().UTC()))
		if !listed() {
			t.Fatal("missing audio")
		}
		if _, err := a.Call(ctx, wechatFilePrefix+"status", []byte("{}")); err != nil {
			t.Fatal(err)
		}
		g, e := a.wechatFiles(ctx)
		if e != nil {
			t.Fatal(e)
		}
		result, e := a.Call(ctx, wechatFilePrefix+"audio", sampleAudio(t, g.dir))
		if e != nil {
			t.Fatal(e)
		}
		checkAudio(t, g.dir, result)
	})
}
