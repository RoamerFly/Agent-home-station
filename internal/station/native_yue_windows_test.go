package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/companion"
)

func approveMusic(t *testing.T, f *localHomeFixture, caller, mode string) comfyDecision {
	t.Helper()
	n, e := strconv.ParseUint(os.Getenv("AHS_YUE_PORT"), 10, 16)
	if e != nil {
		t.Fatal(e)
	}
	row := workshopTestScope(t, f, "yue", "native_comfy", caller)
	q := comfyDecision{Music: true, Caller: caller, Port: uint16(n), Review: row.Review, Revision: row.Revision}
	code, view := f.request("POST", nativeComfyRoute+"/inspect", q, true)
	if code != 200 {
		t.Fatal(code, view)
	}
	q.Action, q.Selected, q.Stamp = "approve", []string{mode}, view["stamp"].(string)
	if code, b := f.request("PUT", nativeComfyRoute, q, true); code != 200 {
		t.Fatal(code, b)
	}
	row = workshopTestScope(t, f, "yue", "native_comfy", caller)
	return comfyDecision{Action: "disable", Music: true, Caller: caller, Revision: row.Revision}
}

func runMusic(t *testing.T, x companion.ToolAccess, dir, mode string) {
	t.Helper()
	checkPublicListing(t, x, nativeMusicName, true)
	call := func(raw string) string {
		t.Helper()
		out, e := x.Call(t.Context(), nativeMusicName, []byte(raw))
		if e != nil {
			t.Fatal(raw, e)
		}
		return out
	}
	ref := ""
	if mode == "cover" {
		b, e := os.ReadFile(os.Getenv("AHS_YUE_WAV"))
		if e != nil || os.MkdirAll(dir, 0700) != nil || os.WriteFile(filepath.Join(dir, "参考.wav"), b, 0600) != nil {
			t.Fatal("fixture")
		}
		ref = `,"reference":"参考.wav"`
	}
	out := call(`{"action":"run","workflow":"` + mode + `","inputs":{"style":"folk","lyrics":"hello","duration_seconds":1,"seed":7}` + ref + `}`)
	var job comfybridge.Job
	if json.Unmarshal([]byte(out), &job) != nil || job.State != "submitted" || job.ID == "" {
		t.Fatal(out)
	}
	if out = call(`{"action":"status","task_id":"` + job.ID + `"}`); !strings.Contains(out, "completed") {
		t.Fatal(out)
	}
	out = call(`{"action":"export","task_id":"` + job.ID + `","path":"song.flac"}`)
	if st, e := os.Stat(filepath.Join(dir, "song.flac")); e != nil || st.Size() == 0 {
		t.Fatal(out, e)
	}
}

func TestNativeYuE(t *testing.T) {
	base := os.Getenv("AHS_YUE_ROOT")
	if base == "" {
		t.Skip("requires test_yue_standalone.py and project CLI")
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(base, "publictools")
	allowProductWrite(t, f, "station", "bilibili", "douyin")
	active := func() bool { return true }
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		t.Run(caller, func(t *testing.T) {
			mode := "original"
			if caller == "douyin" {
				mode = "cover"
			}
			disable := approveMusic(t, f, caller, mode)
			var x *localToolSet
			if caller == "station" {
				x = noticeToolSet(t, f, "song", true)
			} else {
				x = creatorDirectoryTools(t, f, caller, "song-"+caller)
			}
			x.bindNativeProject(active)
			x.bindReaders(active)
			g, e := x.fileGrant(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			runMusic(t, x, filepath.Join(g.Directory, "projects"), mode)
			if code, b := f.request("PUT", nativeComfyRoute, disable, true); code != 200 || x.ValidateGenerationSources(t.Context()) == nil {
				t.Fatal(code, b)
			}
		})
	}
	t.Run("wechat", func(t *testing.T) {
		t.Setenv("AHS_NATIVE_PREVIEW_ROOT", base)
		testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, in companion.Input) {
			allowProductWrite(t, f, "wechat")
			approveMusic(t, f, "wechat", "cover")
			a.SetTrace(trace(in.Sender, in.Sender, "owner-song", time.Now().UTC()))
			checkPublicListing(t, a, nativeMusicName, true)
			g, e := a.wechatFiles(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			runMusic(t, a, g.dir, "cover")
		})
	})
}
