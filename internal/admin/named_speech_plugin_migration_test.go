package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"wechat-bot/internal/pluginhost"
	catalog "wechat-bot/plugins"
)

// writeNamedSpeechMigrationManifest creates only public synthetic registration
// metadata and placeholder resources.  It never creates a voice catalogue or
// a private model/reference, because migration proof must not depend on either.
func writeNamedSpeechMigrationManifest(t *testing.T, m *Manager) (public, manifest, python string) {
	t.Helper()
	public = filepath.Join(m.managedRoot(), "public_workspace")
	project := filepath.Join(public, "projects", "gpt-sovits")
	models := filepath.Join(public, "models", "gpt-sovits")
	python = filepath.Join(public, "runtimes", "gpt-sovits", "python")
	for _, dir := range []string{project, models, filepath.Dir(python), filepath.Join(public, "manifests")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(python, []byte("synthetic managed interpreter"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest = filepath.Join(public, "manifests", "gpt-sovits.json")
	raw, err := json.Marshal(map[string]string{"id": "gpt-sovits", "root": project, "python": python, "base_models": models})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(manifest, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return public, manifest, python
}

func configureNamedSpeechMigrationLegacy(t *testing.T, f *webFixture) []byte {
	t.Helper()
	legacy := readLegacySpeechTestConfig(t, f.manager)
	// The local named route is deliberately independent from the cloud default.
	legacy.TTSEnabled, legacy.Key = false, ""
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err = writePrivate(filepath.Join(f.dir, "speech-config.json"), raw); err != nil {
		t.Fatal(err)
	}
	writeLegacySpeechMigrationFixture(t, f.manager, legacy)
	return raw
}

// Exercise the historical preview with its real declaration. The shipped
// speech adapter has since retired this route and must block installation.
func legacyNamedPreview(t *testing.T, m *Manager) pluginMigrationPreview {
	t.Helper()
	dir := legacySpeechPackageFixture(t)
	pkg, err := pluginhost.Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string, dst any) {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || json.Unmarshal(raw, dst) != nil {
			t.Fatal("invalid historical speech fixture", name)
		}
	}
	contract := catalog.Contract{Package: pkg}
	read("config.schema.json", &contract.Configuration)
	var caps struct {
		Capabilities []pluginhost.Capability `json:"capabilities"`
	}
	read("capabilities.json", &caps)
	contract.Capabilities = caps.Capabilities
	packages := migrationCatalog()
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	digest := namedSpeechSHA(raw)
	packages["speech"] = pluginMigrationPackage{Version: pkg.Version, CatalogSHA256: digest, ExpectedDigest: digest, Status: pkg.Status, Permissions: pkg.Permissions, namedSpeech: catalogDeclaresNamedSpeech(contract)}
	a, err := m.pluginMigrationPreviewFor(t.Context(), packages)
	if err != nil {
		t.Fatal(err)
	}
	return pluginMigrationPreview{Accounts: []pluginMigrationAccount{a}}
}

func TestNamedSpeechMigrationUsesVerifiedPublicManifestOnly(t *testing.T) {
	useOfficialMigrationCatalog(t)
	f := setup(t)
	legacy := configureNamedSpeechMigrationLegacy(t, f)
	public, _, _ := writeNamedSpeechMigrationManifest(t, f.manager)
	resources := migrationRegistrationSnapshot(t, public)

	preview := legacyNamedPreview(t, f.manager)
	step := previewStep(t, preview, "speech")
	if step.Status != "ready_for_administrator_review" || !step.LegacyEnabled || !step.EligibleToEnable || step.ProposedEnabled || string(step.Values["local_profile_id"]) != `"gpt-sovits"` || string(step.update.Values["local_profile_id"]) != `"gpt-sovits"` || step.ResourceProof == nil || step.ResourceProof.Source != "gpt-sovits-manifest" || !step.ResourceProof.Present || len(step.ResourceProof.VersionSHA256) != 64 || preview.Accounts[0].SourceHashes["named_speech_resource_version"] != step.ResourceProof.VersionSHA256 {
		t.Fatalf("named resource was not safely mapped: %#v %#v", step, preview.Accounts[0].SourceHashes)
	}
	encoded, _ := json.Marshal(preview)
	if strings.Contains(string(encoded), public) || strings.Contains(string(encoded), "gpt-sovits/python") {
		t.Fatalf("private filesystem details leaked in preview: %s", encoded)
	}
	assertMigrationStoreAbsent(t, f.manager)
	if got := migrationRegistrationSnapshot(t, public); !equalStringMap(resources, got) {
		t.Fatal("read-only named migration changed public registration")
	}

	current, err := f.manager.pluginMigrationPreview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	retired := previewStep(t, current, "speech")
	if retired.Status != "blocked" || retired.ResourceProof != nil || retired.EligibleToEnable || !migrationStringContains(retired.RequiredMissing, "official_named_speech_adapter_not_declared_by_speech_plugin") {
		t.Fatal("retired named adapter admitted")
	}
	if _, _, _, err = f.manager.applyPluginMigration(context.Background(), "test", "speech", retired.ApplySourceHash, retired.Package.ExpectedDigest, retired.Permissions); err == nil {
		t.Fatal("retired speech adapter installed with named profile")
	}
	assertMigrationStoreAbsent(t, f.manager)
	if source, readErr := os.ReadFile(filepath.Join(f.dir, "speech-config.json")); readErr != nil || string(source) != string(legacy) {
		t.Fatal("migration changed legacy speech configuration", readErr)
	}
}

func TestNamedSpeechMigrationProofChangeInvalidatesApproval(t *testing.T) {
	useOfficialMigrationCatalog(t)
	f := setup(t)
	configureNamedSpeechMigrationLegacy(t, f)
	public, _, python := writeNamedSpeechMigrationManifest(t, f.manager)
	first := legacyNamedPreview(t, f.manager)
	before := previewStep(t, first, "speech")
	if before.ResourceProof == nil || before.Status != "ready_for_administrator_review" {
		t.Fatal("synthetic named registration was not verified", before)
	}
	if err := os.WriteFile(python, []byte("synthetic managed interpreter changed"), 0600); err != nil {
		t.Fatal(err)
	}
	resources := migrationRegistrationSnapshot(t, public)
	second := legacyNamedPreview(t, f.manager)
	after := previewStep(t, second, "speech")
	if after.ResourceProof == nil || before.ApplySourceHash == after.ApplySourceHash || before.ResourceProof.VersionSHA256 == after.ResourceProof.VersionSHA256 || first.Accounts[0].SourceHashes["named_speech_resource_version"] == second.Accounts[0].SourceHashes["named_speech_resource_version"] {
		t.Fatalf("changed managed resource did not invalidate approval: before=%#v after=%#v", before, after)
	}
	if _, _, _, err := f.manager.applyPluginMigration(t.Context(), "test", "speech", before.ApplySourceHash, before.Package.ExpectedDigest, before.Permissions); err == nil {
		t.Fatal("stale named speech approval was applied")
	}
	assertMigrationStoreAbsent(t, f.manager)
	// The registered manifest intentionally contains paths beneath the public
	// workspace. Previewing it must neither rewrite those public files nor
	// expose their paths through the derived resource proof.
	sum := sha256.Sum256([]byte("synthetic managed interpreter changed"))
	proofJSON, err := json.Marshal(after.ResourceProof)
	if err != nil {
		t.Fatal(err)
	}
	privatePathJSON, _ := json.Marshal(f.dir)
	publicPathJSON, _ := json.Marshal(public)
	privatePath := strings.Trim(string(privatePathJSON), `"`)
	publicPath := strings.Trim(string(publicPathJSON), `"`)
	if hex.EncodeToString(sum[:]) == after.ResourceProof.VersionSHA256 || strings.Contains(string(proofJSON), privatePath) || strings.Contains(string(proofJSON), publicPath) {
		t.Fatal("resource proof became a raw file hash or exposed public resource paths")
	}
	if got := migrationRegistrationSnapshot(t, public); !equalStringMap(resources, got) {
		t.Fatal("proof refresh rewrote public registration")
	}
}

func TestNamedSpeechMigrationWithoutRegisteredManifestKeepsCloudPreview(t *testing.T) {
	useOfficialMigrationCatalog(t)
	f := setup(t)
	legacy := configureNamedSpeechMigrationLegacy(t, f)
	preview, err := f.manager.pluginMigrationPreview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	step := previewStep(t, preview, "speech")
	if _, ok := step.Values["local_profile_id"]; ok || step.ResourceProof != nil || step.LegacyEnabled || step.EligibleToEnable || step.Status != "ready_for_administrator_review" {
		t.Fatal("missing local registration changed cloud-only migration preview", step)
	}
	if source, readErr := os.ReadFile(filepath.Join(f.dir, "speech-config.json")); readErr != nil || string(source) != string(legacy) {
		t.Fatal("preview changed cloud legacy configuration", readErr)
	}
}

func TestNamedSpeechMigrationDoesNotInferProfileWithoutDeclaredContract(t *testing.T) {
	useOfficialMigrationCatalog(t)
	f := setup(t)
	configureNamedSpeechMigrationLegacy(t, f)
	writeNamedSpeechMigrationManifest(t, f.manager)
	packages := migrationCatalog()
	pkg := packages["speech"]
	pkg.namedSpeech = false // fixture for a pre-0.2 package contract.
	packages["speech"] = pkg
	account, err := f.manager.pluginMigrationPreviewFor(t.Context(), packages)
	if err != nil {
		t.Fatal(err)
	}
	var step pluginMigrationStep
	for _, item := range account.Plugins {
		if item.Plugin == "speech" {
			step = item
			break
		}
	}
	if _, ok := step.Values["local_profile_id"]; ok || step.ResourceProof != nil || step.Status != "blocked" || !migrationStringContains(step.RequiredMissing, "official_named_speech_adapter_not_declared_by_speech_plugin") {
		t.Fatal("unreviewed package contract inferred named speech support", step)
	}
}

func equalStringMap(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}
