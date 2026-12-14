// Package documentbridge runs approved portable document tools on copies of
// explicitly selected files. It has no dependency on station or chat state.
package documentbridge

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

const Name = "project_workspace_document"

var ErrAccess = errors.New("文档查读授权、文件或工具版本已变化，请核对后重新授权")

type Package struct {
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

func Discover(directory string, catalog pluginhost.ToolCatalog) (Approval, Package) {
	var result Approval
	var pkg Package
	for _, row := range catalog.Tools {
		if row.ID != "document-workshop" {
			continue
		}
		if result.Descriptor != "" || row.Status != "ready" || row.Standalone == nil || row.Standalone.Mode != "cli" || row.Standalone.Entrypoint != "Tool.exe" || len(row.Dependencies) != 0 || !pluginhost.DependencyCompatible(">=0.1.16 <0.2.0", row.Version) {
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
		if err != nil || len(raw) > 1<<20 || fmt.Sprintf("%x", sha256.Sum256(raw)) != row.DescriptorSHA256 || json.Unmarshal(raw, &pkg) != nil || pkg.Files["runtime/standalone.py"] == "" {
			return Approval{}, Package{}
		}
		pkg.Directory = dir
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
