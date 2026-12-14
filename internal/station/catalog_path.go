package station

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workspacefs"
)

// catalogPackageDir resolves a package by the stable plugin ID in plugin.json.
// The on-disk folder may include a human-readable purpose suffix, for example
// "yue-作曲", while the package ID remains "yue" for protocol compatibility.
func catalogPackageDir(root, id string) (string, error) {
	scan := scanToolDirectory(root)
	if scan.conflicts[id] {
		return "", errors.New("catalog_package_conflict")
	}
	if source, ok := scan.packages[id]; ok {
		return source.directory, nil
	}
	return "", errors.New("catalog_package_not_found")
}

// Discovery reads only the manifest. Installation snapshots and verifies the
// exact digest displayed to the administrator before accepting any code.
type discoveredToolPackage struct {
	external   bool
	standalone bool
	pluginhost.Package
	directory string
	digest    string
}

var discoveredToolID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

type toolDirectoryScan struct {
	packages  map[string]discoveredToolPackage
	conflicts map[string]bool
}

func (scan toolDirectoryScan) duplicateIDs() []string {
	ids := make([]string, 0, len(scan.conflicts))
	for id := range scan.conflicts {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func discoverToolPackages(directory string) map[string]discoveredToolPackage {
	return scanToolDirectory(directory).packages
}

// Manual resolution and automatic discovery must agree even when one of two
// copies uses the bare ID as its directory name. Never pick the first match.
func scanToolDirectory(directory string) toolDirectoryScan {
	return scanComponentDirectory(directory, "plugin.json")
}

func scanComponentDirectory(directory, descriptor string) toolDirectoryScan {
	return scanCatalog(directory, descriptor, false)
}

func scanCatalog(directory, descriptor string, taskControl bool) toolDirectoryScan {
	scan := toolDirectoryScan{make(map[string]discoveredToolPackage), make(map[string]bool)}
	packages := scan.packages
	if directory == "" {
		return scan
	}
	directory, err := filepath.Abs(directory)
	if err != nil {
		return scan
	}
	root, err := workspacefs.OpenPath(directory)
	if err != nil {
		return scan
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return scan
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return scan
	}

	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		child, err := workspacefs.OpenExistingDirectory(root, entry.Name())
		if err != nil {
			continue
		}
		manifest, err := workspacefs.OpenRegular(child, descriptor)
		child.Close()
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(manifest, (1<<20)+1))
		manifest.Close()
		var p struct {
			pluginhost.Package
			Standalone json.RawMessage `json:"standalone"`
		}
		if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &p) != nil || !discoveredToolID.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" {
			continue
		}
		if _, exists := packages[p.ID]; exists {
			scan.conflicts[p.ID] = true
		}
		digest := sha256.Sum256(raw)
		packages[p.ID] = discoveredToolPackage{Package: p.Package, standalone: len(p.Standalone) > 0, directory: filepath.Join(directory, entry.Name()), digest: hex.EncodeToString(digest[:])}
	}
	refs, err := componentrefs.Load(root)
	if err != nil {
		return toolDirectoryScan{make(map[string]discoveredToolPackage), make(map[string]bool)}
	}
	for id, ref := range refs {
		if ref.Directory != "" {
			if _, exists := packages[id]; exists {
				scan.conflicts[id] = true
				continue
			}
			child, e := ref.Open(descriptor)
			if e != nil {
				continue
			}
			f, e := workspacefs.OpenRegular(child, descriptor)
			child.Close()
			if e != nil {
				continue
			}
			raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
			f.Close()
			var p struct {
				pluginhost.Package
				Standalone json.RawMessage `json:"standalone"`
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(raw))
			if e != nil || len(raw) > 1<<20 || digest != ref.Manifest || json.Unmarshal(raw, &p) != nil || p.ID != id || strings.TrimSpace(p.Name) == "" {
				continue
			}
			packages[id] = discoveredToolPackage{Package: p.Package, standalone: len(p.Standalone) > 0, directory: ref.Directory, digest: digest, external: true}
		}
		if ref.Disabled && !(taskControl && descriptor == "plugin.json" && id == "project-development") {
			delete(packages, id)
		}
	}
	for id := range scan.conflicts {
		delete(packages, id)
	}
	for _, id := range []string{"mobile-control", "catalog", "registrations", "validation"} {
		delete(packages, id)
		delete(scan.conflicts, id)
	}
	return scan
}

func (p discoveredToolPackage) compatible() bool {
	return p.Runtime.Transport == "mcp-stdio" && p.hostCompatible()
}

func (p discoveredToolPackage) hostCompatible() bool {
	return !p.external && !p.standalone && p.Runtime.Transport != "native-cli" && p.SchemaVersion == 1 && p.HostProtocol == pluginhost.Protocol && p.Status == "ready" &&
		p.Runtime.Entrypoint != "" && p.Files[p.Runtime.Entrypoint] != "" &&
		(slices.Contains(p.Platforms, runtime.GOOS) || slices.Contains(p.Platforms, runtime.GOOS+"-"+runtime.GOARCH))
}
