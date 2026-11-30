package station

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLocalComfyPersonalTemplatesMigrationPreservesWorkflows(t *testing.T) {
	home := t.TempDir()
	oldRoot := filepath.Join(home, "workflows", "comfyui")
	if err := localComfyInstallStarters(oldRoot); err != nil {
		t.Fatal(err)
	}
	before, err := loadLocalComfyWorkflows(oldRoot)
	if err != nil {
		t.Fatal(err)
	}
	newRoot, err := localComfyPersonalTemplateRoot(t.Context(), home)
	if err != nil || newRoot != filepath.Join(home, "templates", "comfyui") {
		t.Fatalf("migrate: %q %v", newRoot, err)
	}
	after, err := loadLocalComfyWorkflows(newRoot)
	if err != nil || len(after) != len(before) {
		t.Fatalf("migrated workflows: %d %v", len(after), err)
	}
	for i := range before {
		if before[i].ID != after[i].ID || before[i].Fingerprint != after[i].Fingerprint || before[i].Digest != after[i].Digest {
			t.Fatalf("existing job fingerprint changed: %s", before[i].ID)
		}
	}
	if err := filepath.WalkDir(oldRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(oldRoot, path)
		if err != nil {
			return err
		}
		original, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		migrated, err := os.ReadFile(filepath.Join(newRoot, rel))
		if err != nil {
			return err
		}
		if !bytes.Equal(original, migrated) {
			t.Errorf("migrated file bytes changed: %s", rel)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(oldRoot, "registry.json")); err != nil {
		t.Fatalf("rollback source removed: %v", err)
	}
	second, err := localComfyPersonalTemplateRoot(t.Context(), home)
	if err != nil || second != newRoot {
		t.Fatalf("retry: %q %v", second, err)
	}
}

func TestLocalComfyPersonalTemplatesConflictingDestinationIsPreserved(t *testing.T) {
	home := t.TempDir()
	oldRoot := filepath.Join(home, "workflows", "comfyui")
	if err := localComfyInstallStarters(oldRoot); err != nil {
		t.Fatal(err)
	}
	newRoot := filepath.Join(home, "templates", "comfyui")
	if err := os.MkdirAll(newRoot, 0700); err != nil {
		t.Fatal(err)
	}
	conflict := filepath.Join(newRoot, "user-graph.json")
	if err := os.WriteFile(conflict, []byte(`{"user":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := localComfyPersonalTemplateRoot(t.Context(), home); err == nil {
		t.Fatal("conflicting template directory was accepted")
	}
	if content, err := os.ReadFile(conflict); err != nil || string(content) != `{"user":true}` {
		t.Fatalf("conflicting user file changed: %q %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(oldRoot, "registry.json")); err != nil {
		t.Fatalf("old registration changed: %v", err)
	}
}

func TestLocalComfyPersonalTemplatesFreshHome(t *testing.T) {
	home := t.TempDir()
	root, err := localComfyPersonalTemplateRoot(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	if err := localComfyInstallStarters(root); err != nil {
		t.Fatal(err)
	}
	if workflows, err := loadLocalComfyWorkflows(root); err != nil || len(workflows) == 0 {
		t.Fatalf("new templates unavailable: %d %v", len(workflows), err)
	}
}

func TestLocalComfyPersonalTemplatesConcurrentFirstUse(t *testing.T) {
	home := t.TempDir()
	if err := localComfyInstallStarters(filepath.Join(home, "workflows", "comfyui")); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := localComfyPersonalTemplateRoot(t.Context(), home)
			errors <- err
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatalf("parallel first use: %v", err)
		}
	}
}
