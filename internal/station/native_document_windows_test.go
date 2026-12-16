package station

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceDocument(t *testing.T) {
	base := os.Getenv("AHS_DOCUMENT_BRIDGE_ROOT")
	if base == "" {
		t.Skip("set AHS_DOCUMENT_BRIDGE_ROOT to a preview with project-development and document-workshop under publictools")
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	s := f.handler.chat.projectTools
	s.options.CatalogDirectory = filepath.Join(base, "publictools")
	turn := func(id string) *localToolSet {
		x := noticeToolSet(t, f, id, true)
		x.bindNativeProject(func() bool { return true })
		return x
	}
	view := func() workshopReview {
		t.Helper()
		row := localProjectToolByID(t, f, documentPackage)
		raw, _ := json.Marshal(row["native_document"])
		var r workshopReview
		if string(raw) == "null" || json.Unmarshal(raw, &r) != nil {
			t.Fatal(row)
		}
		return r
	}
	if view().Review != "" {
		t.Fatal("no project approval")
	}
	p := localProjectToolByID(t, f, "project-development")["native_project"].(map[string]any)
	if code, b := f.request("PUT", nativeProjectRoute, projectDecision{Action: "approve", Review: p["review"].(string), Targets: []string{"station", "bilibili", "douyin"}}, true); code != 200 {
		t.Fatal(code, b)
	}
	old := turn("old")
	before := view()
	if before.Active || before.Review == "" {
		t.Fatal(before)
	}
	d := workshopDecision{Action: "approve", Review: before.Review}
	if code, _ := f.request("PUT", nativeDocumentRoute, d, false); code != 403 {
		t.Fatal(code)
	}
	if code, b := f.request("PUT", nativeDocumentRoute, d, true); code != 200 {
		t.Fatal(code, b)
	}
	active := view()
	if !active.Active {
		t.Fatal(active)
	}
	x := turn("document")
	bili := creatorDirectoryTools(t, f, "bilibili", "bili")
	bili.bindNativeProject(func() bool { return true })
	for tools, want := range map[*localToolSet]bool{x: true, old: false, bili: false} {
		list, err := tools.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, v := range list {
			if v.Name == nativeDocumentName {
				found = true
			}
		}
		if found != want {
			t.Fatal("document scope", found, want)
		}
	}
	status := localWorkspaceToolCall(t, x, "station_tool_manage", map[string]string{"action": "status", "tool_id": documentPackage})
	if !strings.Contains(status, `"station_authorized":true`) || strings.Contains(status, active.Revision) {
		t.Fatal(status)
	}
	grant, err := x.fileGrant(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(grant.Directory, "projects")
	txt := filepath.Join(t.TempDir(), "test.txt")
	if err = os.WriteFile(txt, []byte("OfflineSample2026"), 0600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(s.options.CatalogDirectory, documentPackage, "Tool.exe")
	if b, e := exec.Command(exe, "create", "--input", txt, "--output", filepath.Join(dir, "资料.docx")).CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	read := map[string]any{"operation": "inspect", "path": "资料.docx", "limit": 7}
	denyDirectoryCall(t, old, nativeDocumentName, read)
	denyDirectoryCall(t, bili, nativeDocumentName, read)
	denyDirectoryCall(t, x, nativeDocumentName, map[string]any{"operation": "inspect", "path": "../资料.docx"})
	got := localWorkspaceToolCall(t, x, nativeDocumentName, read)
	var reply struct {
		Version  string `json:"resource_version"`
		Evidence struct {
			Text   string `json:"text"`
			Offset int    `json:"next_text_offset"`
		} `json:"evidence"`
	}
	if json.Unmarshal([]byte(got), &reply) != nil || reply.Version == "" || reply.Evidence.Text != "Offline" || reply.Evidence.Offset != 7 || strings.Contains(got, dir) {
		t.Fatal(got)
	}
	read["resource_version"] = reply.Version
	read["offset"] = 7
	if got = localWorkspaceToolCall(t, x, nativeDocumentName, read); !strings.Contains(got, "Sample2") {
		t.Fatal(got)
	}
	read["resource_version"] = "stale"
	denyDirectoryCall(t, x, nativeDocumentName, read)
	read["resource_version"] = reply.Version
	sampleOCRImage(t, dir)
	got = localWorkspaceToolCall(t, x, nativeDocumentName, map[string]any{"operation": "ocr", "path": "sample.png", "language": "eng"})
	if !strings.Contains(got, "2026") || !strings.Contains(got, "needs_review") {
		t.Fatal(got)
	}
	// A live station grant cannot be reused to approve a creator. Neither
	// changing an app scope nor reloading the card can revive an old turn.
	decide := func(d workshopDecision, want int) {
		t.Helper()
		if code, b := f.request("PUT", nativeDocumentRoute, d, true); code != want {
			t.Fatal(d.Caller, code, b)
		}
	}
	if len(active.Apps) != 3 || active.Apps[2].Caller != "wechat" || active.Apps[2].Review != "" || active.Apps[0].Caller != "bilibili" || active.Apps[1].Caller != "douyin" {
		t.Fatal(active)
	}
	decide(workshopDecision{Caller: "wechat", Action: "approve", Review: active.Review}, 409)
	decide(workshopDecision{Caller: "douyin", Action: "approve", Review: active.Apps[0].Review}, 409)
	for _, scope := range active.Apps[:2] {
		if scope.Active || scope.Review == "" {
			t.Fatal(scope)
		}
		decide(workshopDecision{Caller: scope.Caller, Action: "approve", Review: scope.Review}, 200)
	}
	apps := view()
	if !apps.Active || !apps.Apps[0].Active || !apps.Apps[1].Active {
		t.Fatal(apps)
	}
	denyDirectoryCall(t, bili, nativeDocumentName, read)
	sessions := map[string]*localToolSet{}
	for _, app := range []string{"bilibili", "douyin"} {
		tools := creatorDirectoryTools(t, f, app, app+"-document")
		tools.bindNativeProject(func() bool { return true })
		sessions[app] = tools
		list, err := tools.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		visible := false
		for _, item := range list {
			if item.Name == nativeDocumentName {
				visible = true
			}
		}
		if !visible {
			t.Fatal(app, "missing document tool")
		}
		scope, e := tools.fileGrant(t.Context())
		if e != nil || scope.Directory == grant.Directory {
			t.Fatal(app, "project isolation", e)
		}
		target := filepath.Join(scope.Directory, "projects", "资料.docx")
		token := "ONLY-" + app
		if e = os.WriteFile(txt, []byte(token), 0600); e != nil {
			t.Fatal(e)
		}
		if b, e := exec.Command(exe, "create", "--input", txt, "--output", target).CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
		denyDirectoryCall(t, tools, nativeDocumentName, read)
		got = localWorkspaceToolCall(t, tools, nativeDocumentName, map[string]string{"operation": "inspect", "path": "资料.docx"})
		if !strings.Contains(got, token) || strings.Contains(got, "Offline") || strings.Contains(got, dir) {
			t.Fatal(app, got)
		}
	}
	bscope := apps.Apps[0]
	decide(workshopDecision{Caller: "bilibili", Revision: bscope.Revision, Action: "disable"}, 200)
	after := view()
	if !after.Active || after.Apps[0].Active || !after.Apps[1].Active {
		t.Fatal(after)
	}
	if sessions["bilibili"].ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("Bilibili source retained")
	}
	if x.ValidateGenerationSources(t.Context()) != nil || sessions["douyin"].ValidateGenerationSources(t.Context()) != nil {
		t.Fatal("unrelated document grant lost")
	}
	denyDirectoryCall(t, sessions["bilibili"], nativeDocumentName, map[string]string{"operation": "inspect", "path": "资料.docx"})
	if code, b := f.request("PUT", nativeDocumentRoute, workshopDecision{Action: "disable", Revision: active.Revision}, true); code != 200 {
		t.Fatal(code, b)
	}
	if x.ValidateGenerationSources(t.Context()) == nil {
		t.Fatal("used document permission not revoked")
	}
	denyDirectoryCall(t, x, nativeDocumentName, read)
	if _, _, e := turn("after").nativeAccess(t.Context()); e != nil {
		t.Fatal("project permission lost", e)
	}
}

func sampleOCRImage(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `Add-Type -AssemblyName System.Drawing; $b=[Drawing.Bitmap]::new(900,200); $g=[Drawing.Graphics]::FromImage($b);$g.Clear([Drawing.Color]::White);$g.DrawString('TEST 2026',[Drawing.Font]::new('Arial',60),[Drawing.Brushes]::Black,50,40);$b.Save("$pwd/sample.png",[Drawing.Imaging.ImageFormat]::Png)`)
	cmd.Dir = dir
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
}
