package pluginhost

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func catalogFixture(t *testing.T, root, folder, id string, extra map[string]any) string {
	t.Helper()
	dir := filepath.Join(root, folder)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, name := range []string{"config.schema.json", "ui.schema.json", "capabilities.json", "README.md", "PERMISSIONS.md", "MIGRATION.md", "CHANGELOG.md", "adapter.json"} {
		raw := []byte("{}")
		if name == "capabilities.json" {
			raw = []byte(`{"version":1,"capabilities":[{"id":"demo.read","description":"test","implementation":"ready","discoverable":true,"input_schema":{"type":"object"},"output_schema":{"type":"object"}}]}`)
		}
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
		files[name] = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	doc := map[string]any{"schema_version": 1, "id": id, "name": "demo", "version": "1.2.3", "host_protocol": 1, "status": "ready",
		"platforms": []string{"windows-amd64"}, "runtime": Runtime{Transport: "http-adapter", Entrypoint: "adapter.json"},
		"files": files, "private_test_field": "never-export-this"}
	for key, value := range extra {
		doc[key] = value
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "plugin.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDiscoverToolsMixedCatalog(t *testing.T) {
	root := t.TempDir()
	catalogFixture(t, root, "改名 工具", "ok", map[string]any{"optional_dependencies": []string{"missing"}})
	catalogFixture(t, root, "dup-a", "dup", nil)
	dup := catalogFixture(t, root, "dup-b", "dup", nil)
	if err := os.Remove(filepath.Join(dup, "README.md")); err != nil {
		t.Fatal(err)
	}
	catalogFixture(t, root, "bad-platform", "bad-platform", map[string]any{"platforms": []string{"linux-amd64"}})
	catalogFixture(t, root, "bad-entry", "bad-entry", map[string]any{"standalone": StandaloneEntry{Mode: "cli", Entrypoint: "../../untrusted.exe"}})
	catalogFixture(t, root, "bad-dep", "bad-dep", map[string]any{"optional_dependencies": []string{"bad-dep"}})
	catalogFixture(t, root, "missing-python", "missing-python", map[string]any{"runtime": Runtime{"mcp-stdio", "runtime/main.py"}})
	catalogFixture(t, root, "pending", "pending", map[string]any{"runtime": Runtime{Transport: "unbound"}, "status": "migration-pending"})
	c, err := DiscoverTools(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Tools) != 2 || c.Tools[0].ID != "pending" || c.Tools[0].Delivery != "source_only" || c.Tools[1].ID != "ok" || c.Tools[1].Delivery != "host_adapter" || len(c.Tools[1].Capabilities) != 1 {
		t.Fatalf("bad catalog: %+v", c)
	}
	codes := []string{}
	for _, issue := range c.Issues {
		codes = append(codes, issue.Code)
	}
	for _, expected := range []string{"duplicate_id", "invalid_package_files", "unsupported_platform", "invalid_standalone", "invalid_dependency", "invalid_entrypoint", "dependency_missing"} {
		if !slices.Contains(codes, expected) {
			t.Errorf("missing %s in %v", expected, codes)
		}
	}
	raw, _ := json.Marshal(c)
	if strings.Contains(string(raw), "never-export-this") || strings.Contains(string(raw), filepath.Base(root)) {
		t.Fatal("private data exposed")
	}
}

func TestDiscoverToolsDependencyGraph(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"one", "two"} {
		catalogFixture(t, root, key, key, map[string]any{"dependencies": []string{map[string]string{"one": "two", "two": "one"}[key]}})
	}
	catalogFixture(t, root, "parent", "parent", map[string]any{"dependencies": []string{"one"}})
	catalogFixture(t, root, "ok", "ok", map[string]any{"optional_dependencies": []string{"one"}})
	catalogFixture(t, root, "wrong", "wrong", map[string]any{"dependencies": Dependencies{{ID: "ok", Version: "^2.0.0"}}})
	catalogFixture(t, root, "valid", "valid", map[string]any{"dependencies": Dependencies{{ID: "ok", Version: "^1.0.0"}}})
	c, err := DiscoverTools(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Tools) != 2 || c.Tools[0].ID != "ok" || c.Tools[1].ID != "valid" {
		t.Fatal(c)
	}
	var cycle, conflict, optional, unavailable bool
	for _, issue := range c.Issues {
		switch issue.Code {
		case "dependency_cycle":
			cycle = true
		case "dependency_incompatible":
			conflict = issue.Installed == "1.2.3" && issue.Required == "^2.0.0"
		case "dependency_unavailable":
			if issue.ID == "parent" {
				unavailable = true
			}
			if issue.ID == "ok" {
				optional = issue.Optional
			}
		}
	}
	if !cycle || !conflict || !optional || !unavailable {
		t.Fatal(c.Issues)
	}
}

func TestDiscoverToolsNoLinkedMembers(t *testing.T) {
	root := t.TempDir()
	dir := catalogFixture(t, root, "tool", "tool", nil)
	outside := filepath.Join(t.TempDir(), "README.md")
	member := filepath.Join(dir, "README.md")
	if err := os.Rename(member, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, member); err != nil {
		t.Skip(err)
	}
	c, err := DiscoverTools(root)
	if err != nil || len(c.Tools) != 0 || len(c.Issues) != 1 || c.Issues[0].Code != "invalid_package_files" {
		t.Fatal(c, err)
	}
}
