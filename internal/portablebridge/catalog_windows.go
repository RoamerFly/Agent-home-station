// Package portablebridge runs approved portable tools on copies of
// explicitly selected files. It has no dependency on station or chat state.
package portablebridge

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workspacefs"
)

var ErrAccess = errors.New("项目授权、文件或工具版本已变化，请核对后重新授权")

type Package struct {
	native    bool
	Directory string
	Files     map[string]string
}

type Approval struct {
	Directory  string `json:"directory"`
	Version    string `json:"version"`
	Descriptor string `json:"descriptor"`
	Python     string `json:"python_sha256"`
	PDF        bool   `json:"pdf"`
	OCR        bool   `json:"ocr"`
}

func Discover(directory, id, versions string, catalog pluginhost.ToolCatalog) (Approval, Package) {
	return discover(directory, id, versions, catalog, false)
}

// DiscoverNative stages the approved executable alone without adding an interpreter.
func DiscoverNative(directory, id, versions string, catalog pluginhost.ToolCatalog) (Approval, Package) {
	return discover(directory, id, versions, catalog, true)
}

// DiscoverWithFiles stages only the named manifest assets alongside the native executable.
func DiscoverWithFiles(directory, id, versions string, catalog pluginhost.ToolCatalog, assets ...string) (Approval, Package) {
	return discover(directory, id, versions, catalog, true, assets...)
}
func discover(directory, id, versions string, catalog pluginhost.ToolCatalog, native bool, assets ...string) (Approval, Package) {
	var result Approval
	var pkg Package
	for _, row := range catalog.Tools {
		if row.ID != id {
			continue
		}
		if result.Descriptor != "" || row.Status != "ready" || row.Standalone == nil || row.Standalone.Mode != "cli" || row.Standalone.Entrypoint != "Tool.exe" || len(row.Dependencies) != 0 || !pluginhost.DependencyCompatible(versions, row.Version) {
			return Approval{}, Package{}
		}
		dir := row.ProgramDirectory(directory)
		root, err := workspacefs.OpenPath(dir)
		if err != nil {
			return Approval{}, Package{}
		}
		defer root.Close()
		f, err := workspacefs.OpenRegular(root, "plugin.json")
		if err != nil {
			return Approval{}, Package{}
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		if err != nil || len(raw) > 1<<20 || fmt.Sprintf("%x", sha256.Sum256(raw)) != row.DescriptorSHA256 || json.Unmarshal(raw, &pkg) != nil || pkg.Files["Tool.exe"] == "" || !native && pkg.Files["runtime/standalone.py"] == "" {
			return Approval{}, Package{}
		}
		pkg.Directory = dir
		if native {
			pkg.native = true
			files := map[string]string{"Tool.exe": pkg.Files["Tool.exe"]}
			for _, name := range assets {
				if pkg.Files[name] == "" || !filepath.IsLocal(name) {
					return Approval{}, Package{}
				}
				files[name] = pkg.Files[name]
			}
			pkg.Files = files
			result = Approval{Directory: dir, Version: row.Version, Descriptor: row.DescriptorSHA256}
			continue
		}
		py, _ := Runtime(dir)
		if py == "" {
			return Approval{}, Package{}
		}
		result = Approval{Directory: dir, Version: row.Version, Descriptor: row.DescriptorSHA256, Python: py,
			PDF: pkg.Files["runtime/pdf/modules.zip"] != "", OCR: pkg.Files["runtime/ocr/tesseract/tesseract.exe"] != ""}
	}
	return result, pkg
}

const pythonIndex = "runtime/python/runtime-manifest.json"

// The embedded interpreter has a separate file index outside plugin.json.
func Runtime(directory string) (string, map[string]string) {
	root, err := workspacefs.OpenPath(directory)
	if err != nil {
		return "", nil
	}
	defer root.Close()
	f, err := workspacefs.OpenRegular(root, filepath.FromSlash(pythonIndex))
	if err != nil {
		return "", nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	var index struct {
		Files map[string]string `json:"files"`
	}
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &index) != nil || index.Files["python.exe"] == "" {
		return "", nil
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), index.Files
}
