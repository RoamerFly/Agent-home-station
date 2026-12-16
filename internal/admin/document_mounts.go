package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"wechat-bot/internal/packagecheckout"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workspacefs"
)

// Only library code needed by a document script is copied. The installed
// entrypoint, package metadata and OCR executables stay outside the sandbox.
var documentLibraries = []string{"document_logic.py", "document_runtime.py", "native_pdf.py", "reportlab_image.py"}

type documentMounts struct {
	SDK, Packages, Fonts string
}

func (m documentMounts) paths() []string {
	var paths []string
	for _, path := range []string{m.SDK, m.Packages, m.Fonts} {
		if path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

func (m documentMounts) source(path string) string {
	switch path {
	case m.SDK:
		return "document_sdk"
	case m.Packages:
		return "document_python_packages"
	case m.Fonts:
		return "document_fonts"
	}
	return ""
}

func validDocumentSDK(path string, installed pluginhost.InstalledPackage) bool {
	root, err := workspacefs.OpenPath(path)
	if err != nil {
		return false
	}
	defer root.Close()
	dir, err := workspacefs.OpenDirectory(root, ".")
	if err != nil {
		return false
	}
	names, err := dir.Readdirnames(len(documentLibraries) + 1)
	dir.Close()
	if err != nil || len(names) != len(documentLibraries) {
		return false
	}
	for _, name := range names {
		if !slices.Contains(documentLibraries, name) {
			return false
		}
		file, err := workspacefs.OpenRegular(root, name)
		if err != nil {
			return false
		}
		hash := sha256.New()
		_, err = io.Copy(hash, io.LimitReader(file, pluginhost.MaxExpandedBytes+1))
		file.Close()
		if err != nil || hex.EncodeToString(hash.Sum(nil)) != installed.Package.Files["runtime/"+name] {
			return false
		}
	}
	return true
}

func publishDocumentSDK(ctx context.Context, dir, key string, source *os.Root, installed pluginhost.InstalledPackage) bool {
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	if exists, err := packagecheckout.ExistingDirectory(root, key); err != nil || exists {
		return err == nil
	}
	stageName, stage, err := packagecheckout.NewStage(root)
	if err != nil {
		return false
	}
	defer func() {
		if stageName != "" {
			_ = root.RemoveAll(stageName)
		}
	}()
	defer stage.Close()
	var total int64
	for _, file := range documentLibraries {
		name := "runtime/" + file
		if err := packagecheckout.CopyCheckedFile(ctx, source, stage, name, installed.Package.Files[name], &total); err != nil {
			return false
		}
	}
	if stage.Close() != nil || ctx.Err() != nil {
		return false
	}
	if root.Rename(stageName, key) != nil {
		// A concurrent call may have published the same immutable version.
		exists, err := packagecheckout.ExistingDirectory(root, key)
		return err == nil && exists
	}
	stageName = ""
	return true
}

// A document dependency is never a general command runtime. Only an active
// artifact workspace with both package grants can mount this version.
func (p *permittedTools) documentScriptMounts(ctx context.Context, prepare bool) documentMounts {
	var none documentMounts
	task, err := p.artifactTaskKey("")
	if err != nil || !p.artifactTaskAllowed() || !validProjectDirectory(filepath.Join(p.executionContext().Private, "tasks", task)) || !p.documentWorkshopAvailable(ctx, false) {
		return none
	}
	store, project, ok := p.checkoutAdapter(ctx)
	if !ok {
		return none
	}
	installed, err := store.Installed(ctx, documentWorkshopPluginID)
	if err != nil || !slices.Contains(installed.Permissions, "artifact.read") {
		return none
	}
	config, err := store.Configuration(ctx, documentWorkshopPluginID)
	if err != nil {
		return none
	}
	key := agentID("document-sdk-v1", installed.Digest, strconv.Itoa(installed.Revision), strconv.Itoa(config.Revision), project.Digest, strconv.Itoa(project.Revision))
	cache := filepath.Join(p.manager.dir, "script-libraries")
	sdk := filepath.Join(cache, key, "runtime")
	if !prepare && !validProjectDirectory(sdk) {
		return none
	}
	source, err := verifiedCheckoutSource(store, installed)
	if err != nil {
		return none
	}
	defer source.Close()
	if prepare && !publishDocumentSDK(ctx, cache, key, source, installed) {
		return none
	}
	if !validDocumentSDK(sdk, installed) {
		return none
	}
	result := documentMounts{SDK: sdk}
	if options, e := runtimeDeploymentOptions(); e == nil && options.DocumentRuntimeRoot != "" {
		root, err := workspacefs.OpenPath(options.DocumentRuntimeRoot)
		if err == nil {
			defer root.Close()
			if manifest, e := workspacefs.OpenRegular(root, "runtime-manifest.json"); e == nil {
				manifest.Close()
				for name, field := range map[string]*string{"python-packages": &result.Packages, "fonts": &result.Fonts} {
					path := filepath.Join(options.DocumentRuntimeRoot, name)
					if validProjectDirectory(path) {
						*field = path
					}
				}
			}
		}
	}
	// Publishing a copy can outlive a configuration change. Neither a
	// completed copy nor a cached directory is proof of current permission.
	for _, pin := range []pluginhost.InstalledPackage{installed, project} {
		current, err := store.Installed(ctx, pin.Package.ID)
		if err != nil || !current.Enabled || current.Removed || current.Revision != pin.Revision || current.Digest != pin.Digest {
			return none
		}
	}
	current, err := store.Configuration(ctx, documentWorkshopPluginID)
	if err != nil || current.Revision != config.Revision || p.checkArtifactTask(ctx, task) != nil {
		return none
	}
	return result
}
