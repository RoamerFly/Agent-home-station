package station

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCatalogPackageDirResolvesPurposeSuffix(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "yue-作曲")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"id":"yue","name":"作曲"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := catalogPackageDir(root, "yue")
	if err != nil || got != dir {
		t.Fatalf("catalogPackageDir() = %q, %v; want %q", got, err, dir)
	}
}

func TestCatalogPackageDirRejectsDuplicateIDs(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{"yue", "yue-作曲", "another-copy", "other"} {
		pkg := filepath.Join(directory, name)
		if err := os.Mkdir(pkg, 0700); err != nil {
			t.Fatal(err)
		}
		id := "yue"
		if name == "other" {
			id = name
		}
		if err := os.WriteFile(filepath.Join(pkg, "plugin.json"), []byte(`{"id":"`+id+`","name":"fixture"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scan := scanToolDirectory(directory)
	if !slices.Equal(scan.duplicateIDs(), []string{"yue"}) || len(scan.packages) != 1 || scan.packages["other"].ID != "other" {
		t.Fatalf("wrong conflict isolation: %#v", scan)
	}
	if path, err := catalogPackageDir(directory, "yue"); err == nil || path != "" {
		t.Fatalf("ambiguous manual resolution: %q %v", path, err)
	}
}

func TestComponentCatalogSeparatesSourceFromInstallation(t *testing.T) {
	base := t.TempDir()
	f := newLocalHomeFixture(t, filepath.Join(base, "host"), filepath.Join(base, "workspace"))
	f.login()
	if status, _ := f.request("POST", "/api/local/home", map[string]string{"action": "initialize"}, true); status != http.StatusOK {
		t.Fatal(status)
	}
	directory := t.TempDir()
	f.handler.chat.projectTools.options.CatalogDirectory = directory
	assertState := func(want string, available bool) {
		t.Helper()
		view := localProjectToolByID(t, f, "project-development")
		if view["catalog_state"] != want || view["catalog_available"] != available || view["installed"] != false || view["enabled"] != false {
			t.Fatalf("wanted %s: %#v", want, view)
		}
	}
	assertState("missing", false)
	raw, err := os.ReadFile(filepath.Join("..", "..", "plugins", "project-development", "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		t.Helper()
		pkg := filepath.Join(directory, name)
		if err := os.MkdirAll(pkg, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg, "plugin.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("project-development", append(raw, ' '))
	assertState("version_mismatch", false)
	write("project-development", raw)
	assertState("manifest_compatible", true)
	write("project-development-项目开发", raw)
	assertState("duplicate", false)
	code, body := f.request("PUT", "/api/local/project-tools/project-development", map[string]any{"action": "install", "approve_artifacts": true}, true)
	if code != http.StatusConflict {
		t.Fatalf("ambiguous install: %d %#v", code, body)
	}

	appRoot := t.TempDir()
	f.handler.home.appCatalog = appRoot
	if err := os.Mkdir(filepath.Join(appRoot, "wechat"), 0700); err != nil {
		t.Fatal(err)
	}
	row := localCatalogApplication(t, f)
	if row["catalog_state"] != "invalid" || row["source_available"] != false || row["install_state"] != "not_installed" {
		t.Fatal(row)
	}
}

func TestExternalToolConfigLocation(t *testing.T) {
	dir := t.TempDir()
	const id = "synthetic-tool"
	check := func(want string) {
		t.Helper()
		if got := externalToolConfigDirectory(dir, id); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	write := func(root string) {
		t.Helper()
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, externalToolConfigFile), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	preferred := filepath.Join(dir, "project-tools", id)
	old := filepath.Join(dir, id)
	check(preferred)
	write(old)
	check(old)
	write(preferred)
	check(preferred)
	standard := filepath.Join(dir, "publictools", id)
	write(standard)
	check(standard)
	migrated := filepath.Join(dir, "tools", id)
	write(migrated)
	check(migrated)
}
