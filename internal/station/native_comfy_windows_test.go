package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/comfybridge/comfytest"
	"wechat-bot/internal/companion"
)

func workflowRoot(t *testing.T) string {
	t.Helper()
	base := os.Getenv("AHS_COMFY_PREVIEW_ROOT")
	if base == "" {
		t.Skip("needs local ComfyUI and project-development CLI previews")
	}
	return base
}
func approveWorkflow(t *testing.T, f *localHomeFixture, backend *comfytest.Server, caller string) {
	t.Helper()
	row := workshopTestScope(t, f, "comfyui", "native_comfy", caller)
	q := comfyDecision{Caller: caller, Port: backend.Port, Directory: backend.Directory, Review: row.Review, Revision: row.Revision}
	if q.Review == "" {
		t.Fatal("missing review", caller)
	}
	code, view := f.request("POST", nativeComfyRoute+"/inspect", q, true)
	if code != 200 {
		t.Fatal(code, view)
	}
	q.Action, q.Selected, q.Stamp = "approve", []string{"sample"}, view["stamp"].(string)
	if code, b := f.request("PUT", nativeComfyRoute, q, true); code != 200 {
		t.Fatal(code, b)
	}
}
func runStationWorkflow(t *testing.T, x companion.ToolAccess, dir string) string {
	t.Helper()
	call := func(raw string) string {
		t.Helper()
		out, e := x.Call(t.Context(), nativeComfyName, []byte(raw))
		if e != nil {
			t.Fatal(raw, e)
		}
		return out
	}
	if out := call(`{"action":"list"}`); !strings.Contains(out, "width") || !strings.Contains(out, `"export":true`) {
		t.Fatal("missing parameters or project right", out)
	}
	var job comfybridge.Job
	out := call(`{"action":"run","workflow":"sample","inputs":{"width":96}}`)
	if json.Unmarshal([]byte(out), &job) != nil || job.State != "submitted" || job.ID == "" || strings.Contains(out, "ticket") {
		t.Fatal(out)
	}
	if out = call(`{"action":"status","task_id":"` + job.ID + `"}`); !strings.Contains(out, "completed") {
		t.Fatal(out)
	}
	if out = call(`{"action":"cancel","task_id":"` + job.ID + `"}`); !strings.Contains(out, `"cancel_dispatched":false`) {
		t.Fatal(out)
	}
	out = call(`{"action":"export","task_id":"` + job.ID + `","path":"product.png"}`)
	if st, e := os.Stat(filepath.Join(dir, "product.png")); e != nil || st.Size() == 0 {
		t.Fatal(out, e)
	}
	return job.ID
}
func TestNativeWorkflowStation(t *testing.T) {
	base := workflowRoot(t)
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(base, "publictools")
	backend := comfytest.Start(t)
	active := func() bool { return true }
	prior := noticeToolSet(t, f, "before-workflow", true)
	prior.bindReaders(active)
	approveWorkflow(t, f, backend, "station")
	checkPublicListing(t, prior, nativeComfyName, false)
	alone := noticeToolSet(t, f, "without-project", true)
	alone.bindReaders(active)
	checkPublicListing(t, alone, nativeComfyName, true)
	if out, e := alone.Call(t.Context(), nativeComfyName, []byte(`{"action":"list"}`)); e != nil || !strings.Contains(out, `"export":false`) {
		t.Fatal(out, e)
	}
	allowProductWrite(t, f, "station", "bilibili", "douyin")
	var previous string
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		var x *localToolSet
		if caller == "station" {
			x = noticeToolSet(t, f, "main-workflow", true)
		} else {
			prev := creatorDirectoryTools(t, f, caller, caller+"-prior")
			prev.bindReaders(active)
			checkPublicListing(t, prev, nativeComfyName, false)
			approveWorkflow(t, f, backend, caller)
			x = creatorDirectoryTools(t, f, caller, caller+"-workflow")
		}
		x.bindNativeProject(active)
		x.bindReaders(active)
		checkPublicListing(t, x, nativeComfyName, true)
		if previous != "" {
			if _, e := x.Call(t.Context(), nativeComfyName, []byte(`{"action":"status","task_id":"`+previous+`"}`)); e == nil {
				t.Fatal("crossed entry")
			}
		}
		grant, e := x.fileGrant(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		previous = runStationWorkflow(t, x, filepath.Join(grant.Directory, "projects"))
		row := workshopTestScope(t, f, "comfyui", "native_comfy", caller)
		if code, b := f.request("PUT", nativeComfyRoute, comfyDecision{Action: "disable", Caller: caller, Revision: row.Revision}, true); code != 200 {
			t.Fatal(code, b)
		}
		if x.ValidateGenerationSources(t.Context()) == nil {
			t.Fatal("reused after revoke")
		}
	}
	if backend.Posts.Load() != 3 || backend.Cancels.Load() != 3 {
		t.Fatal("unexpected submissions")
	}
}
func TestNativeWorkflowWechat(t *testing.T) {
	t.Setenv("AHS_NATIVE_PREVIEW_ROOT", workflowRoot(t))
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, in companion.Input) {
		backend := comfytest.Start(t)
		allowProductWrite(t, f, "wechat")
		approveWorkflow(t, f, backend, "wechat")
		checkPublicListing(t, a, nativeComfyName, false)
		a.SetTrace(trace("fixture-room@chatroom", in.Sender, "group-workflow", time.Now().UTC()))
		checkPublicListing(t, a, nativeComfyName, false)
		a.SetTrace(trace(in.Sender, in.Sender, "owner-workflow", time.Now().UTC()))
		checkPublicListing(t, a, nativeComfyName, true)
		if _, e := a.Call(t.Context(), wechatFilePrefix+"status", []byte("{}")); e != nil {
			t.Fatal(e)
		}
		g, e := a.wechatFiles(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		id := runStationWorkflow(t, a, g.dir)
		grants := a.projectScope.grants.View()
		grants.Media = false
		if _, e = a.projectScope.grants.Save(grants); e != nil {
			t.Fatal(e)
		}
		if a.ValidateGenerationSources(t.Context()) == nil {
			t.Fatal("used stale permissions")
		}
		a.SetTrace(trace(in.Sender, in.Sender, "owner-workflow-status", time.Now().UTC()))
		checkPublicListing(t, a, nativeComfyName, true)
		if _, e = a.Call(t.Context(), nativeComfyName, []byte(`{"action":"run","workflow":"sample","inputs":{"width":96}}`)); e == nil {
			t.Fatal("media disabled")
		}
		if out, e := a.Call(t.Context(), nativeComfyName, []byte(`{"action":"jobs"}`)); e != nil || !strings.Contains(out, id) {
			t.Fatal(out, e)
		}
	})
}
