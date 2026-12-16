package station

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
)

func approveDocumentOutput(t *testing.T, f *localHomeFixture, caller string) {
	t.Helper()
	scope := workshopTestScope(t, f, documentPackage, "native_document_output", caller)
	if scope.Active || scope.Review == "" {
		t.Fatal("output scope", scope)
	}
	if code, b := f.request("PUT", nativeDocumentOutputRoute, workshopDecision{Caller: caller, Action: "approve", Review: scope.Review}, true); code != 200 {
		t.Fatal(code, b)
	}
}

func createProjectDoc(t *testing.T, dir string, call func(json.RawMessage) (string, error)) {
	t.Helper()
	if e := os.WriteFile(filepath.Join(dir, "文本.txt"), []byte("private-sample"), 0600); e != nil {
		t.Fatal(e)
	}
	got, e := call(json.RawMessage(`{"operation":"create","path":"文本.txt","output":"新文档.docx","title":"测试"}`))
	if e != nil || !strings.Contains(got, "task_id") || strings.Contains(got, "private-sample") || strings.Contains(got, dir) {
		t.Fatal(e, got)
	}
	z, e := zip.OpenReader(filepath.Join(dir, "新文档.docx"))
	if e != nil {
		t.Fatal(e)
	}
	defer z.Close()
	doc, err := z.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	doc.Close()
}

func TestWorkspaceDocumentOutput(t *testing.T) {
	root := os.Getenv("AHS_DOCUMENT_BRIDGE_ROOT")
	if root == "" {
		t.Skip("use extracted project and OCR document tools")
	}
	f := registeredCreatorFixture(t, "bilibili", "douyin")
	f.handler.chat.projectTools.options.CatalogDirectory = filepath.Join(root, "publictools")
	allowProductWrite(t, f, "station", "bilibili", "douyin")
	scope := workshopTestScope(t, f, documentPackage, "native_document", "station")
	if code, _ := f.request("PUT", nativeDocumentOutputRoute, workshopDecision{Caller: "station", Action: "approve", Review: scope.Review}, true); code != 409 {
		t.Fatal("read review approved output", code)
	}
	for _, caller := range []string{"station", "bilibili", "douyin"} {
		approveDocumentOutput(t, f, caller)
		var x *localToolSet
		if caller == "station" {
			x = noticeToolSet(t, f, "output-main", true)
		} else {
			x = creatorDirectoryTools(t, f, caller, "output-"+caller)
		}
		x.bindNativeProject(func() bool { return true })
		tools, e := x.List(t.Context())
		if e != nil || !slices.ContainsFunc(tools, func(v mcptools.Tool) bool { return v.Name == nativeDocumentOutputName }) || slices.ContainsFunc(tools, func(v mcptools.Tool) bool { return v.Name == nativeDocumentName }) {
			t.Fatal("wrong scope", caller, e)
		}
		grant, e := x.fileGrant(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		dir := filepath.Join(grant.Directory, "projects")
		call := func(raw json.RawMessage) (string, error) { return x.Call(t.Context(), nativeDocumentOutputName, raw) }
		if caller == "station" {
			sampleOCRImage(t, dir)
			got, e := call(json.RawMessage(`{"operation":"ocr","path":"sample.png","language":"eng","output":"识别.txt"}`))
			data, readErr := os.ReadFile(filepath.Join(dir, "识别.txt"))
			if e != nil || readErr != nil || !strings.Contains(string(data), "2026") || !strings.Contains(got, "task_id") || strings.Contains(got, "TEST 2026") {
				t.Fatal(e, readErr, got)
			}
		} else {
			createProjectDoc(t, dir, call)
		}
		if len(x.run.Operations) != 1 || x.run.Operations[0].Tool != nativeChangeName {
			t.Fatal("missing write record")
		}
	}
}

func TestWechatProjectDocumentOutput(t *testing.T) {
	testWechatProjectInstalled(t, false, func(t *testing.T, f *localHomeFixture, a *stationAttachmentTools, trace func(string, string, string, time.Time) companion.Input, original companion.Input) {
		ctx := t.Context()
		owner := original.Sender
		allowProductWrite(t, f, "wechat")
		a.SetTrace(trace(owner, owner, "old-output", time.Now().UTC()))
		approveDocumentOutput(t, f, "wechat")
		name := wechatFilePrefix + "document_output"
		listed := func() bool {
			rows, e := a.List(ctx)
			if e != nil {
				t.Fatal(e)
			}
			return slices.ContainsFunc(rows, func(v mcptools.Tool) bool { return v.Name == name })
		}
		if listed() {
			t.Fatal("old message")
		}
		a.SetTrace(trace("fixture-room@chatroom", owner, "group-output", time.Now().UTC()))
		if listed() {
			t.Fatal("group")
		}
		a.SetTrace(trace(owner, owner, "owner-output", time.Now().UTC()))
		if !listed() {
			t.Fatal("missing document output")
		}
		if _, err := a.Call(ctx, wechatFilePrefix+"status", []byte("{}")); err != nil {
			t.Fatal(err)
		}
		g, e := a.wechatFiles(ctx)
		if e != nil {
			t.Fatal(e)
		}
		createProjectDoc(t, g.dir, func(raw json.RawMessage) (string, error) { return a.Call(ctx, name, raw) })
	})
}
