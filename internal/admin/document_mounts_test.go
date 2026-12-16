package admin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func syntheticDocumentEnvironment(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "document-workshop")
	for _, child := range []string{"python-packages", "fonts", "tesseract", "pdf-raster"} {
		dir := filepath.Join(root, child)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "probe.txt"), []byte("synthetic-"+child), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "runtime-manifest.json"), []byte(`{"schema_version":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"document_runtime_root": root})
	t.Setenv("WECHAT_PLUGIN_RUNTIME_CONFIG", string(raw))
	return root
}

func TestDocumentMountsRequireCurrentTaskAndBothPackages(t *testing.T) {
	root := syntheticDocumentEnvironment(t)
	_, accounts := managedAccountPair(t)
	p := accounts[0]
	trace := p.trace
	trace.Sender = "ordinary-member"
	p.SetTrace(trace)
	store := installProjectPluginTestRuntime(t, p)
	cfg := p.manager.agent.config()
	cfg.ExternalReadOnly = []string{filepath.Dir(root), filepath.Join(root, "tesseract")}
	if err := p.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	workspace := func(enabled bool) string {
		t.Helper()
		raw := accountTool(t, p, "artifact_workspace", map[string]any{})
		var w struct {
			SDK      string `json:"document_sdk"`
			Packages string `json:"python_packages"`
			Fonts    string `json:"fonts_dir"`
			Output   string `json:"output_dir"`
		}
		if json.Unmarshal([]byte(raw), &w) != nil || w.Output == "" || (w.SDK != "") != enabled || (w.Packages != "") != enabled || (w.Fonts != "") != enabled {
			t.Fatalf("wrong script resources enabled=%v: %s", enabled, raw)
		}
		return w.SDK
	}
	probe := func(child string) map[string]any {
		return map[string]any{"path": filepath.Join(root, child, "probe.txt")}
	}
	workspace(false)
	deniedAccountTool(t, p, "server_read", probe("fonts"))
	installed := installDocumentWorkshopFixture(t, p)
	original, err := store.PackageDirectory(installed.Digest)
	if err != nil {
		t.Fatal(err)
	}
	sdk := workspace(true)
	if pathWithin(original, sdk) {
		t.Fatal("process mounted original package")
	}
	page := readProjectDirectories(t, p, map[string]any{})
	page.expect(t, "document_sdk", sdk, "list", "read", "search")
	page.expect(t, "document_fonts", filepath.Join(root, "fonts"), "list", "read", "search")
	page.expect(t, "document_python_packages", filepath.Join(root, "python-packages"), "list", "read", "search")
	if slices.Contains(page.ReadOnly, root) || slices.Contains(page.ReadOnly, filepath.Dir(root)) {
		t.Fatal("broad runtime mount")
	}
	accountTool(t, p, "server_read", probe("fonts"))
	deniedAccountTool(t, p, "server_read", probe("tesseract"))
	deniedAccountTool(t, p, "server_read", map[string]any{"path": filepath.Join(original, "runtime", "main.py")})
	deniedAccountTool(t, p, "server_write", map[string]any{"path": filepath.Join(sdk, "new.py"), "content": "forbidden"})
	sdkRead := map[string]any{"path": filepath.Join(sdk, "document_logic.py"), "length": 200}
	read := accountTool(t, p, "server_read", sdkRead)
	ref, err := p.RetainToolOutput(t.Context(), "server_read", read)
	if err != nil || ref == "" {
		t.Fatal("cannot retain SDK page", err)
	}
	pageArgs, _ := json.Marshal(map[string]string{"result_id": ref})
	if _, err = p.readToolOutput(t.Context(), "tool_output_read", pageArgs); err != nil {
		t.Fatal(err)
	}
	trace.TraceID = "another-request"
	p.SetTrace(trace)
	deniedAccountTool(t, p, "server_read", sdkRead)
	trace.TraceID = "same-request"
	p.SetTrace(trace)
	args, _ := json.Marshal(probe("fonts"))
	policy, job, cap := projectPolicyJob(t, p, "server_read", args)
	if err := policy.Check(t.Context(), job, cap); err != nil {
		t.Fatal(err)
	}
	disabled, err := store.SetEnabled(t.Context(), installed.Package.ID, installed.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.readToolOutput(t.Context(), "tool_output_read", pageArgs); err == nil {
		t.Fatal("retained SDK page survived revocation")
	}
	if err := policy.Check(t.Context(), job, cap); err == nil {
		t.Fatal("accepted disabled document grant")
	}
	workspace(false)
	deniedAccountTool(t, p, "server_read", sdkRead)
	deniedAccountTool(t, p, "server_read", probe("fonts"))
	if _, err = store.SetEnabled(t.Context(), installed.Package.ID, disabled.Revision, true); err != nil {
		t.Fatal(err)
	}
	fresh := workspace(true)
	if fresh == sdk || strings.Contains(fresh, original) {
		t.Fatal("revived stale SDK")
	}
	if err = policy.Check(t.Context(), job, cap); err == nil {
		t.Fatal("re-enabled plugin revived an old operation")
	}
	if err = os.WriteFile(filepath.Join(fresh, "rogue.py"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	deniedAccountTool(t, p, "server_read", map[string]any{"path": filepath.Join(fresh, "rogue.py")})
}

func TestProjectDirectoryRuntimeIndexDoesNotPromoteSiblings(t *testing.T) {
	_, accounts := managedAccountPair(t)
	p := accounts[0]
	installProjectPluginTestRuntime(t, p)
	root := t.TempDir()
	external, private := filepath.Join(root, "windows-media"), filepath.Join(root, "windows-python-cli")
	for _, dir := range []string{external, private} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(private, "python.exe"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := p.manager.agent.config()
	cfg.ExternalReadOnly = []string{external}
	if err := p.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"python": filepath.Join(private, "python.exe")})
	t.Setenv("WECHAT_PLUGIN_RUNTIME_CONFIG", string(raw))
	var index struct {
		Tools []packagedTool `json:"tools"`
	}
	out := accountTool(t, p, "server_tools", map[string]any{"id": "python.cli"})
	if json.Unmarshal([]byte(out), &index) != nil || len(index.Tools) != 1 || index.Tools[0].Available || index.Tools[0].Path != "" || index.Tools[0].ExecutionEnabled {
		t.Fatal("external registration granted its sibling", out)
	}
	w := accountTool(t, p, "artifact_workspace", map[string]any{})
	if strings.Contains(w, `"python":`) || strings.Contains(w, `"script_execution":`) || !strings.Contains(w, `"execution_enabled":false`) {
		t.Fatal("unavailable Python advertised")
	}
}
