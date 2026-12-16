//go:build windows

package admin

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWindowsNotesRejectAncestorJunction(t *testing.T) {
	f, p := trustedAgent(t)
	f.manager.config.Companion.Permissions.Remember = true
	c := f.manager.agent.config()
	c.CrossConversation = true
	if err := f.manager.agent.save(c); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(p.executionContext().Private, "global")
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "memory"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "memory", "secret.md"), []byte("synthetic outside notes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(global, global+"-original"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", global, outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("test junction unavailable: %v %s", err, output)
	}
	if result, err := p.Call(context.Background(), "workspace_read", json.RawMessage(`{"global":true,"name":"secret.md"}`)); err == nil {
		t.Fatal("junction escaped notes grant", result)
	}
}

func TestWindowsProjectSourceRejectsCheckoutJunction(t *testing.T) {
	_, p := trustedAgent(t)
	store := installProjectPluginTestRuntime(t, p)
	item, err := store.Installed(t.Context(), projectPluginID)
	if err != nil {
		t.Fatal(err)
	}
	name, err := checkoutPluginDirectory(projectPluginID, item.Digest)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(p.executionContext().Conversation, "tool-sources")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	link := filepath.Join(root, name)
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
	deniedAccountTool(t, p, "project_checkout_plugin", map[string]any{"plugin_id": projectPluginID, "package_digest": item.Digest})
	for _, d := range readProjectDirectories(t, p, map[string]any{}).Directories {
		if d.Path == link || d.Source == "tool_checkout" {
			t.Fatal("redirected copy listed", d)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("redirected copy changed", err)
	}
}

func TestWindowsVoiceRegistrationRejectsJunction(t *testing.T) {
	_, p, _, public := voiceAgentFixture(t)
	root := p.manager.publicVoiceLibrary()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "model.ckpt"), []byte("synthetic public-voice"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join(root, "redirect"), outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cannot prepare test junction: %v %s", err, out)
	}
	public.Weights[0].Relative = "redirect/model.ckpt"
	publicVoiceObjectCatalogue(t, root, public.Weights[0])
	if got, err := p.Call(t.Context(), "voice_library_prepare", json.RawMessage(`{"voice_id":"public-synthetic"}`)); err == nil || got != "" {
		t.Fatal("junction outside registration accepted", got)
	}
}

func TestWindowsArtifactRejectsOutputJunction(t *testing.T) {
	_, p, _, a := artifactPipelineFixture(t)
	item, err := p.MaterializeArtifactForTask(t.Context(), a.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err = os.WriteFile(filepath.Join(outside, "outside.txt"), []byte("synthetic outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(item.OutputDir, item.OutputDir+"-original"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", item.OutputDir, outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("test junction unavailable: %v %s", err, output)
	}
	if got, err := p.PublishArtifactForTask(t.Context(), ArtifactPublishRequest{Path: "outside.txt"}); err == nil || got != "" {
		t.Fatal("published external document", got, err)
	}
	if _, _, err = fileBytesAndHash(t.Context(), filepath.Join(item.OutputDir, "outside.txt"), 1024); err == nil {
		t.Fatal("preview read outside document")
	}
}

func TestWindowsDocumentScriptRejectsDependencyJunction(t *testing.T) {
	_, pair := managedAccountPair(t)
	p := pair[0]
	env := syntheticDocumentEnvironment(t)
	store := installProjectPluginTestRuntime(t, p)
	installDocumentWorkshopFixture(t, p)
	fonts := filepath.Join(env, "fonts")
	if err := os.Rename(fonts, fonts+"-original"); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "marker.txt"), []byte("synthetic outside"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", fonts, outside)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
	raw := accountTool(t, p, "artifact_workspace", map[string]any{})
	var w struct {
		SDK      string `json:"document_sdk"`
		Fonts    string `json:"fonts_dir"`
		Packages string `json:"python_packages"`
	}
	if json.Unmarshal([]byte(raw), &w) != nil || w.Fonts != "" || w.Packages == "" || w.SDK == "" {
		t.Fatal(raw)
	}
	deniedAccountTool(t, p, "server_read", map[string]any{"path": filepath.Join(fonts, "marker.txt")})
	host, err := p.scopedHostConfig(json.RawMessage(`{"global":true}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range host.Isolation.ReadOnly {
		if dir == w.SDK || dir == w.Packages || dir == fonts {
			t.Fatal("account-wide dependency mount")
		}
	}
	installed, err := store.Installed(t.Context(), projectPluginID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetEnabled(t.Context(), projectPluginID, installed.Revision, false); err != nil {
		t.Fatal(err)
	}
	if paths := p.documentScriptMounts(t.Context(), true).paths(); len(paths) != 0 {
		t.Fatal("project disabled but dependencies remained", paths)
	}
}

func TestSpeechScopeWindowsJunction(t *testing.T) {
	f := setup(t)
	public, _, _ := writeNamedSpeechMigrationManifest(t, f.manager)
	for _, source := range []string{public, filepath.Join(public, "manifests"), filepath.Join(public, "models", "gpt-sovits")} {
		target := source + "-moved"
		if err := os.Rename(source, target); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", source, target)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatal("fixture junction", err, string(output))
		}
		if _, ok, _ := namedSpeechManifestResourceProof(t.Context(), public); ok {
			t.Fatal("linked registration accepted")
		}
		if err := os.Remove(source); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(target, source); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := namedSpeechManifestResourceProof(t.Context(), public); err != nil || !ok {
			t.Fatal("restored registration refused", err)
		}
	}
}
