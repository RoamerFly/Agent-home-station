package admin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSpeechScopeProjectAndDependencies(t *testing.T) {
	f := setup(t)
	public, path, _ := writeNamedSpeechMigrationManifest(t, f.manager)
	ctx := t.Context()
	project, before, err := readSpeechProject(ctx, public)
	if err != nil {
		t.Fatal(err)
	}
	runtimes := filepath.Join(public, "runtimes")
	models := filepath.Join(public, "models")
	library := filepath.Join(models, "voice-library")
	project.Packages = filepath.Join(runtimes, "voice-packages")
	project.TrainingPackages = filepath.Join(runtimes, "training")
	if err := ensureManaged(project.Packages, project.TrainingPackages, library); err != nil {
		t.Fatal(err)
	}
	write := func(s speechProject) {
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(project)
	current, version, err := readSpeechProject(ctx, public)
	if err != nil || version == before {
		t.Fatal("package change did not invalidate proof", err)
	}
	pkg := t.TempDir()
	if !slices.Equal(current.readOnly(pkg), []string{pkg, project.Root, project.Models, filepath.Dir(project.Python), project.Packages}) {
		t.Fatal("unexpected inference mounts")
	}
	if got, err := current.trainingOverlay(public, "train"); err != nil || got != project.TrainingPackages {
		t.Fatal("training overlay unavailable", err)
	}
	if got, err := current.trainingOverlay(public, "preview"); err != nil || got != "" {
		t.Fatal("preview mounted training overlay", err)
	}
	current.TrainingPackages = public
	if _, err := current.trainingOverlay(public, "train"); err == nil {
		t.Fatal("training granted whole public root")
	}
	outside := t.TempDir()
	python := filepath.Join(runtimes, "python.exe")
	if err := os.WriteFile(python, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*speechProject){
		"public":        func(s *speechProject) { s.Root = public },
		"projects":      func(s *speechProject) { s.Root = filepath.Dir(project.Root) },
		"private":       func(s *speechProject) { s.Root = outside },
		"models":        func(s *speechProject) { s.Models = models },
		"library":       func(s *speechProject) { s.Models = library },
		"packages":      func(s *speechProject) { s.Packages = runtimes },
		"outside":       func(s *speechProject) { s.Packages = outside },
		"python":        func(s *speechProject) { s.Python = python },
		"manifest":      func(s *speechProject) { s.Python = path },
		"wrong project": func(s *speechProject) { s.ID = "different" },
	} {
		changed := project
		mutate(&changed)
		write(changed)
		if _, ok, _ := namedSpeechManifestResourceProof(ctx, public); ok {
			t.Fatal(name, "unscoped registration accepted")
		}
	}
}

func TestSpeechScopeRelocatedLibraries(t *testing.T) {
	f, p, private, public := voiceAgentFixture(t)
	x := p.executionContext()
	movedPublic := filepath.Join(t.TempDir(), "public")
	movedPrivate := filepath.Join(t.TempDir(), "private")
	publicFile := public.Weights[0]
	relative, err := filepath.Rel(f.manager.publicVoiceLibrary(), publicFile.Path)
	if err != nil {
		t.Fatal(err)
	}
	publicFile.Relative = relative
	public.Weights[0] = publicFile
	if err := os.Rename(f.manager.publicVoiceLibrary(), movedPublic); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.manager.privateVoiceLibrary(), movedPrivate); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"items": []voiceEntry{public}})
	if err := os.WriteFile(filepath.Join(movedPublic, "catalog.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	marker := func(root, path string) {
		if err := writePrivate(filepath.Join(root, "voice-library-root"), []byte(path)); err != nil {
			t.Fatal(err)
		}
	}
	marker(x.Public, movedPublic)
	marker(x.Private, movedPrivate)
	public.Public = true
	if err := p.verifyNamedSpeechFiles(t.Context(), public, public.Weights); err != nil {
		t.Fatal(err)
	}
	if actual, err := p.namedSpeechFilePath(public, publicFile); err != nil || actual != filepath.Join(movedPublic, relative) {
		t.Fatal("wrong source", actual, err)
	}
	for _, v := range []voiceEntry{public, private} {
		raw := accountTool(t, p, "voice_library_prepare", map[string]any{"voice_id": v.ID})
		var result struct {
			Directory string
			Files     []struct{ Path string }
		}
		if json.Unmarshal([]byte(raw), &result) != nil || len(result.Files) != 1 {
			t.Fatal("missing file", raw)
		}
		parent := x.Conversation
		if !v.Public {
			parent = filepath.Join(x.Private, "global")
		}
		if !strictWorkspaceChild(parent, result.Directory) || strings.Contains(raw, filepath.Base(movedPrivate)+string(os.PathSeparator)+"files") {
			t.Fatal("unscoped destination", raw)
		}
		if bytes, err := os.ReadFile(result.Files[0].Path); err != nil || string(bytes) != "synthetic "+v.ID {
			t.Fatal("wrong content", err)
		}
	}
	marker(x.Private, filepath.Join(x.Public, "models", "private"))
	if _, err := p.hostConfig(); err == nil {
		t.Fatal("private voice in public workspace admitted")
	}
	marker(x.Private, movedPrivate)
	marker(x.Public, movedPrivate)
	if _, err := p.accessibleVoices(); err == nil {
		t.Fatal("private catalogue became public")
	}
	marker(x.Public, filepath.Join(x.Private, "global"))
	if _, err := p.accessibleVoices(); err == nil {
		t.Fatal("global private directory became public")
	}
}

func TestSpeechScopePrivateVoiceCannotBecomeAnotherAccountsProject(t *testing.T) {
	_, pair := managedAccountPair(t)
	path := filepath.Join(t.TempDir(), "package", "voices")
	if err := ensureManaged(filepath.Join(path, "files")); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(pair[1].executionContext().Private, "voice-library-root"), []byte(path)); err != nil {
		t.Fatal(err)
	}
	p := pair[0]
	x := p.executionContext()
	cfg := p.manager.agent.config()
	cfg.ExternalReadOnly = []string{path, filepath.Dir(path), filepath.Join(path, "files")}
	if err := p.manager.agent.save(cfg); err != nil {
		t.Fatal(err)
	}
	actual, err := p.hostConfig()
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range actual.Isolation.ReadOnly {
		if workspacePathsOverlap(root, path) {
			t.Fatal("second account mounted", root)
		}
	}
	for _, base := range []string{x.Public, x.Private} {
		if err := writePrivate(filepath.Join(base, "voice-library-root"), []byte(path)); err != nil {
			t.Fatal(err)
		}
		if _, err := p.voiceLibraryRoot(base == x.Public); err == nil {
			t.Fatal("foreign catalogue accepted")
		}
		if err := os.Remove(filepath.Join(base, "voice-library-root")); err != nil {
			t.Fatal(err)
		}
	}
}
