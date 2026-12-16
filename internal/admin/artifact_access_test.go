package admin

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/pluginhost"
)

func TestArtifactAccessRequiresLiveRequestAndOriginal(t *testing.T) {
	f, p, n, a := artifactPipelineFixture(t)
	task := registerArtifactTask(t, p, "doc-live")
	installed := installDocumentWorkshopFixture(t, p)
	arg, _ := json.Marshal(map[string]string{"artifact_id": a.ID, "source_message_id": p.trace.TraceID})
	policy, _, err := p.newDocumentWorkshopPolicy(t.Context(), "document.inspect", arg)
	if err != nil {
		t.Fatal(err)
	}
	item := policy.materialized[0]
	cap := pluginhost.Capability{ID: "document.inspect", Permissions: []string{"artifact.read"}}
	job := pluginhost.Job{Plugin: documentWorkshopPluginID, Tool: cap.ID, PackageDigest: installed.Digest, Version: installed.Package.Version, ConfigRevision: "0", Context: policy.invocation}
	if err = policy.checkRequest(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(item.InputPath, []byte(strings.Repeat("x", int(item.Bytes))), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = p.readArtifactInput(t.Context(), item, item.Bytes); err == nil {
		t.Fatal("preview accepted replaced original")
	}
	if _, err = policy.CallMetadata(t.Context(), job, cap); err == nil {
		t.Fatal("plugin received replaced original")
	}
	if _, err = policy.Validate(t.Context(), job, cap, json.RawMessage(`{"ok":true,"summary":"ok"}`)); err == nil {
		t.Fatal("accepted result from replaced input")
	}
	if err = os.WriteFile(item.InputPath, []byte("synthetic immutable input"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = policy.CallMetadata(t.Context(), job, cap); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(item.OutputDir, "out.pdf"), []byte("%PDF-synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	task.State = "cancelled"
	if _, err = f.manager.agent.saveTask(task); err != nil {
		t.Fatal(err)
	}
	if err = policy.checkRequest(t.Context()); err == nil {
		t.Fatal("cancelled request admitted for cache")
	}
	if _, err = p.MaterializeArtifactForTask(t.Context(), a.ID, "", ""); err == nil {
		t.Fatal("cancelled task reused copy")
	}
	if _, err = p.PublishArtifactForTask(t.Context(), ArtifactPublishRequest{Path: "out.pdf"}); err == nil {
		t.Fatal("cancelled task published")
	}
	if _, err = p.documentMemory(t.Context(), json.RawMessage(`{"action":"search"}`)); err == nil {
		t.Fatal("cancelled task read notes")
	}
	if n.submits.Load() != 0 {
		t.Fatal("unexpected delivery")
	}
}

type artifactUploadHook struct {
	*fakeTools
	revoke func()
}

func (n *artifactUploadHook) Upload(ctx context.Context, name, typ string, r io.Reader, size int64) (linuxnative.UploadSource, error) {
	out, err := n.fakeTools.Upload(ctx, name, typ, r, size)
	n.revoke()
	return out, err
}

func TestArtifactAccessRevokedDuringUpload(t *testing.T) {
	f, p, n, a := artifactPipelineFixture(t)
	item, err := p.MaterializeArtifactForTask(t.Context(), a.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(item.OutputDir, "out.pdf"), []byte("%PDF-synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	called := false
	f.manager.native = &artifactUploadHook{n, func() {
		called = true
		f.manager.mu.Lock()
		f.manager.config.Companion.Permissions.SendFile = false
		f.manager.mu.Unlock()
	}}
	got, err := p.PublishArtifactForTask(t.Context(), ArtifactPublishRequest{Path: "out.pdf"})
	if err == nil || got != "" || !called || len(p.media) != 0 || f.manager.uploadByID("source-one").ID != "" || n.submits.Load() != 0 {
		t.Fatal("late result escaped", got, err, called)
	}
	items, err := f.manager.loadAssets()
	if err != nil || len(items) != 1 || items[0].ID != a.ID {
		t.Fatal("retained unauthorized result", len(items), err)
	}
}

func TestArtifactAccessGroupSharingKeepsTaskOwnership(t *testing.T) {
	f, p, _, _ := artifactPipelineFixture(t)
	f.manager.mu.Lock()
	f.manager.config.GroupRules = append(f.manager.config.GroupRules, GroupRule{ID: "shared@chatroom"})
	f.manager.mu.Unlock()
	p.trace.Thread = "shared@chatroom"
	p.trace.Sender = "alice"
	registerArtifactTask(t, p, "alice-task")
	a, err := f.manager.rememberAssetFormats(p.trace, assetOriginal{Filename: "group.txt", MIME: "text/plain", Data: []byte("shared original")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	item, err := p.MaterializeArtifactForTask(t.Context(), a.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	p.trace.Sender = "bob"
	if _, err = p.MaterializeArtifactForTask(t.Context(), a.ID, "", ""); err == nil {
		t.Fatal("reused another member's running task")
	}
	registerArtifactTask(t, p, "bob-task")
	got, err := p.MaterializeArtifactForTask(t.Context(), a.ID, "", "")
	if err != nil || got.OutputDir == item.OutputDir {
		t.Fatal("expected isolated copy of shared file", err)
	}
	if _, err = p.MaterializeArtifactForTask(t.Context(), a.ID, "", item.TaskID); err == nil {
		t.Fatal("cross-task materialization")
	}
}

func TestArtifactAccessRejectsWindowsHardLink(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows file identity")
	}
	_, p, _, a := artifactPipelineFixture(t)
	item, err := p.MaterializeArtifactForTask(t.Context(), a.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "external.pdf")
	if err = os.WriteFile(external, []byte("not a task output"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(external, filepath.Join(item.OutputDir, "result.pdf")); err != nil {
		t.Fatal(err)
	}
	if _, err = p.PublishArtifactForTask(t.Context(), ArtifactPublishRequest{Path: "result.pdf"}); err == nil {
		t.Fatal("published hard link")
	}
}

func TestArtifactAccessMemoryRevocationAndMessageBinding(t *testing.T) {
	f, p, _, a := artifactPipelineFixture(t)
	original := p.trace.Sender
	p.trace.Sender = "other"
	p.trace.TraceID = "foreign-id"
	if _, err := f.manager.rememberAssetFormats(p.trace, assetOriginal{Filename: "source.txt", MIME: "text/plain", Data: []byte("synthetic immutable input")}, nil); err != nil {
		t.Fatal(err)
	}
	p.trace.Sender = original
	p.trace.TraceID = "current"
	if _, err := p.artifactAsset(a.ID, "foreign-id"); err == nil {
		t.Fatal("mixed sender and source from separate requests")
	}
	if _, err := p.artifactAsset(a.ID, "synthetic-attachment"); err != nil {
		t.Fatal(err)
	}
	f.manager.mu.Lock()
	f.manager.config.Companion.Permissions.Remember = false
	f.manager.mu.Unlock()
	for _, action := range []string{"save", "read", "search"} {
		raw, _ := json.Marshal(map[string]string{"action": action, "artifact_id": a.ID, "summary": "private"})
		if _, err := p.documentMemory(t.Context(), raw); err == nil {
			t.Fatal("memory disabled", action)
		}
	}
	if p.enabled("artifact_document_memory") {
		t.Fatal("note tool exposed while disabled")
	}
}

func TestArtifactAccessInspectionCacheAndPluginRevocation(t *testing.T) {
	f, p, _, a := artifactPipelineFixture(t)
	installed := installDocumentWorkshopFixture(t, p)
	raw, _ := json.Marshal(map[string]string{"artifact_id": a.ID})
	policy, args, err := p.newDocumentWorkshopPolicy(t.Context(), "document.inspect", raw)
	if err != nil {
		t.Fatal(err)
	}
	key, ok := messageInspectionKey(a.Hash, a.MIME, a.Filename, installed.Digest, args)
	if !ok {
		t.Fatal("no cache key")
	}
	if err = f.manager.saveMessageInspection(a.Hash, key, json.RawMessage(`{"summary":"synthetic cached inspection"}`)); err != nil {
		t.Fatal(err)
	}
	if result, err := p.callDocumentWorkshop(t.Context(), "document.inspect", raw); err != nil || !strings.Contains(result, `"cache_hit":true`) {
		t.Fatal(result, err)
	}
	if _, err = policy.store.SetEnabled(t.Context(), documentWorkshopPluginID, installed.Revision, false); err != nil {
		t.Fatal(err)
	}
	if err = policy.checkRequest(t.Context()); err == nil {
		t.Fatal("policy admitted after disabling plugin")
	}
	if result, err := p.callDocumentWorkshop(t.Context(), "document.inspect", raw); err == nil || result != "" {
		t.Fatal("replayed old inspection after revocation")
	}
	if runtime.GOOS == "windows" {
		cache := filepath.Join(f.manager.messageMediaRoot(), "inspections", a.Hash, key+".json")
		if err = os.Link(cache, filepath.Join(t.TempDir(), "alias.json")); err != nil {
			t.Fatal(err)
		}
		if _, found := f.manager.readMessageInspection(a.Hash, key); found {
			t.Fatal("accepted aliased inspection")
		}
	}
}

func TestArtifactAccessValidatesActualPublishBytes(t *testing.T) {
	_, p, n, a := artifactPipelineFixture(t)
	installDocumentWorkshopFixture(t, p)
	raw, _ := json.Marshal(map[string]string{"artifact_id": a.ID, "filename": "synthetic.pdf"})
	policy, _, err := p.newDocumentWorkshopPolicy(t.Context(), "document.export_pdf", raw)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(policy.materialized[0].OutputDir, "synthetic.pdf")
	cap := pluginhost.Capability{ID: policy.capability}
	job := pluginhost.Job{Plugin: documentWorkshopPluginID, Tool: policy.capability, Context: policy.invocation}
	validate := func(content, title string) error {
		if err = os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		output := map[string]string{"path": path, "role": "delivery_pdf", "mime_type": "application/pdf", "display_name": title}
		result, _ := json.Marshal(map[string]any{"ok": true, "summary": "fixture", "outputs": []any{output}})
		_, e := policy.Validate(t.Context(), job, cap, result)
		return e
	}
	if err = validate("wrong format", "document.pdf"); err == nil || err.Error() != "document_workshop_output_type_invalid" {
		t.Fatal("invalid content", err)
	}
	if err = validate("%PDF-synthetic", "document.txt"); err == nil || err.Error() != "document_workshop_output_type_invalid" {
		t.Fatal("false extension", err)
	}
	if len(p.media) != 0 || n.submits.Load() != 0 {
		t.Fatal("invalid output staged or sent")
	}
	if err = validate("%PDF-synthetic", "document.pdf"); err != nil {
		t.Fatal(err)
	}
	if len(p.media) != 1 || n.submits.Load() != 0 {
		t.Fatal("expected one staged output and no delivery")
	}
}
