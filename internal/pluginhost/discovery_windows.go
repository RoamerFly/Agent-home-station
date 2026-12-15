package pluginhost

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"wechat-bot/internal/componentrefs"
)

// CatalogTool is an integrity-checked declaration, never an execution grant.
// Do not expose arbitrary manifest fields, host routes or local configuration.
type CatalogTool struct {
	External         bool `json:"external,omitempty"`
	programDir       string
	ID               string              `json:"id"`
	Directory        string              `json:"directory"`
	Version          string              `json:"version"`
	Delivery         string              `json:"delivery"`
	Status           string              `json:"status"`
	DescriptorSHA256 string              `json:"descriptor_sha256"`
	Runtime          Runtime             `json:"runtime"`
	PythonVersion    string              `json:"python_version,omitempty"`
	Standalone       *StandaloneEntry    `json:"standalone,omitempty"`
	Permissions      []string            `json:"permissions"`
	Dependencies     Dependencies        `json:"dependencies"`
	Optional         Dependencies        `json:"optional_dependencies"`
	Capabilities     []CatalogCapability `json:"capabilities"`
}

type StandaloneEntry struct {
	Protocol   int    `json:"protocol,omitempty"`
	Mode       string `json:"mode"`
	Entrypoint string `json:"entrypoint"`
}

type CatalogCapability struct {
	ID             string `json:"id"`
	Implementation string `json:"implementation"`
	Discoverable   bool   `json:"discoverable"`
}

type CatalogIssue struct {
	Directory  string `json:"directory"`
	ID         string `json:"id,omitempty"`
	Code       string `json:"code"`
	Dependency string `json:"dependency,omitempty"`
	Required   string `json:"required,omitempty"`
	Installed  string `json:"installed,omitempty"`
	Optional   bool   `json:"optional,omitempty"`
}

// ProgramDirectory resolves an in-memory discovery result. External paths
// must not be serialized in the public tool list.
func (t CatalogTool) ProgramDirectory(group string) string {
	if t.External {
		return t.programDir
	}
	return filepath.Join(group, t.Directory)
}

type ToolCatalog struct {
	registeredDirs []string
	pausedProject  *CatalogTool
	pausedJobs     map[string]CatalogTool
	Tools          []CatalogTool  `json:"tools"`
	Issues         []CatalogIssue `json:"issues"`
}

// RegisteredDirectories also protects paused, conflicting and unavailable packages.
func (c ToolCatalog) RegisteredDirectories() []string { return slices.Clone(c.registeredDirs) }

func catalogLink(st os.FileInfo) bool {
	data, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return st.Mode()&os.ModeSymlink != 0 || ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// ProjectForTask keeps a disabled tool out of discovery while preserving
// access to its original receipt and cancellation protocol.
func (c ToolCatalog) ProjectForTask() (CatalogTool, bool) {
	for _, t := range c.Tools {
		if t.ID == "project-development" {
			return t, false
		}
	}
	if c.pausedProject != nil {
		return *c.pausedProject, true
	}
	return CatalogTool{}, false
}

// ForExistingJobs is only for matching previously approved jobs. Keep
// paused programs out of normal discovery and of approval selection.
func (c ToolCatalog) ForExistingJobs(id string) ToolCatalog {
	if row, ok := c.pausedJobs[id]; ok {
		c.Tools = []CatalogTool{row}
	}
	return c
}

// DiscoverTools reads only descriptors and indexed members within the selected
// root. It does not open a Store, start an interpreter, or search PATH.
func DiscoverTools(directory string) (ToolCatalog, error) {
	result := ToolCatalog{Tools: []CatalogTool{}, Issues: []CatalogIssue{}}
	if directory == "" {
		return result, errors.New("tool root required")
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return result, err
	}
	for path := absolute; ; path = filepath.Dir(path) {
		st, err := os.Lstat(path)
		if err != nil {
			return result, err
		}
		if !st.IsDir() || catalogLink(st) {
			return result, errors.New("invalid tool root")
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	root, err := os.OpenRoot(absolute)
	if err != nil {
		return result, err
	}
	defer root.Close()
	dirs, err := root.Open(".")
	if err != nil {
		return result, err
	}
	defer dirs.Close()
	entries, err := dirs.ReadDir(-1)
	if err != nil {
		return result, err
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	counts := map[string]int{}
	var rows []CatalogTool
	for _, entry := range entries {
		name := entry.Name()
		st, err := entry.Info()
		if err != nil || catalogLink(st) {
			result.Issues = append(result.Issues, CatalogIssue{Directory: name, Code: "inaccessible_or_linked"})
			continue
		}
		if !st.IsDir() {
			continue
		}
		tool, code := inspectTool(root, name)
		if tool.ID != "" {
			counts[tool.ID]++
		}
		if code != "" {
			result.Issues = append(result.Issues, CatalogIssue{Directory: name, ID: tool.ID, Code: code})
		} else {
			rows = append(rows, tool)
		}
	}
	refs, err := componentrefs.Load(root)
	if err != nil {
		return result, err
	}
	for id, ref := range refs {
		if ref.Directory == "" {
			continue
		}
		result.registeredDirs = append(result.registeredDirs, ref.Directory)
		counts[id]++
		external, e := ref.Open("plugin.json")
		if e != nil {
			result.Issues = append(result.Issues, CatalogIssue{Directory: id, ID: id, Code: "external_unavailable"})
			continue
		}
		tool, code := inspectCatalogEntry(external, id, "plugin.json")
		external.Close()
		if code != "" || tool.ID != id || tool.DescriptorSHA256 != ref.Manifest || tool.Delivery != "standalone" {
			result.Issues = append(result.Issues, CatalogIssue{Directory: id, ID: id, Code: "external_changed"})
			continue
		}
		tool.programDir = ref.Directory
		tool.External = true
		rows = append(rows, tool)
	}
	slices.SortStableFunc(rows, func(a, b CatalogTool) int { return strings.Compare(a.Directory, b.Directory) })
	for _, row := range rows {
		if counts[row.ID] != 1 {
			result.Issues = append(result.Issues, CatalogIssue{Directory: row.Directory, ID: row.ID, Code: "duplicate_id"})
			continue
		}
		if refs[row.ID].Disabled {
			if row.ID == "project-development" && len(row.Dependencies) == 0 {
				result.pausedProject = &row
			} else if (row.ID == "external-tools" || row.ID == "comfyui" || row.ID == "yue") && len(row.Dependencies) == 0 {
				if result.pausedJobs == nil {
					result.pausedJobs = map[string]CatalogTool{}
				}
				result.pausedJobs[row.ID] = row
			}
			result.Issues = append(result.Issues, CatalogIssue{Directory: row.Directory, ID: row.ID, Code: "disabled"})
			continue
		}
		result.Tools = append(result.Tools, row)
	}
	result.resolve()
	return result, nil
}

func catalogFile(root *os.Root, name string) (*os.File, error) {
	if !safePath(name) || !filepath.IsLocal(name) {
		return nil, errors.New("invalid member")
	}
	parts := strings.Split(name, "/")
	for i, part := range parts {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return nil, errors.New("invalid member")
		}
		st, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil || catalogLink(st) || (i == len(parts)-1 && !st.Mode().IsRegular()) {
			return nil, errors.New("missing or linked member")
		}
	}
	return root.Open(name)
}

func catalogDocument(root *os.Root, name string) ([]byte, error) {
	f, err := catalogFile(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return nil, errors.New("invalid manifest")
	}
	return raw, nil
}

// Additional resources such as models are outside the source index. Never
// traverse those directories or consider them covered by this integrity check.
func catalogIndex(root *os.Root, prefix string, files map[string]string, capture map[string]*bytes.Buffer) bool {
	seen := map[string]bool{}
	for name, expected := range files {
		key := strings.ToLower(name)
		if seen[key] || !safePath(name) {
			return false
		}
		seen[key] = true
		f, err := catalogFile(root, prefix+name)
		if err != nil {
			return false
		}
		h := sha256.New()
		var dst io.Writer = h
		if out := capture[name]; out != nil {
			dst = io.MultiWriter(h, out)
		}
		_, err = io.Copy(dst, f)
		f.Close()
		if err != nil || hex.EncodeToString(h.Sum(nil)) != expected {
			return false
		}
	}
	return true
}

func catalogExecutable(root *os.Root, entry string) bool {
	if !strings.EqualFold(filepath.Ext(entry), ".exe") {
		return false
	}
	f, err := catalogFile(root, entry)
	if err != nil {
		return false
	}
	defer f.Close()
	// Read only the fixed PE header fields. A catalog scan does not need
	// to parse symbol tables, import tables or sections from an unknown EXE.
	var dos [64]byte
	if _, err := io.ReadFull(f, dos[:]); err != nil || string(dos[:2]) != "MZ" {
		return false
	}
	offset := int64(binary.LittleEndian.Uint32(dos[60:]))
	var header [26]byte
	if _, err := f.ReadAt(header[:], offset); err != nil || offset < 64 {
		return false
	}
	flags := binary.LittleEndian.Uint16(header[22:])
	return string(header[:4]) == "PE\x00\x00" &&
		binary.LittleEndian.Uint16(header[4:]) == 0x8664 &&
		binary.LittleEndian.Uint16(header[24:]) == 0x20b &&
		flags&0x0002 != 0 && flags&0x2000 == 0
}

func catalogPython(root *os.Root) (string, string) {
	const prefix = "runtime/python/"
	raw, err := catalogDocument(root, prefix+"runtime-manifest.json")
	if err != nil {
		return "", "package_python_missing"
	}
	var m struct {
		Version  string            `json:"version"`
		Platform string            `json:"platform"`
		Files    map[string]string `json:"files"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Platform != "windows-x64" {
		return "", "invalid_python_manifest"
	}
	version, ok := parseSemanticVersion(m.Version)
	if !ok || version.major != 3 {
		return "", "invalid_python_manifest"
	}
	base := fmt.Sprintf("python3%d", version.minor)
	for _, key := range []string{"python.exe", base + ".dll", base + ".zip", base + "._pth"} {
		if m.Files[key] == "" {
			return "", "incomplete_python_runtime"
		}
	}
	if !catalogIndex(root, prefix, m.Files, nil) || !catalogExecutable(root, prefix+"python.exe") {
		return "", "invalid_python_runtime"
	}
	return m.Version, ""
}

func inspectTool(parent *os.Root, name string) (CatalogTool, string) {
	root, err := parent.OpenRoot(name)
	if err != nil {
		return CatalogTool{Directory: name}, "unreadable_directory"
	}
	defer root.Close()
	return inspectCatalogEntry(root, name, "plugin.json")
}

// InspectStandalone also covers packages that retain a managed adapter
// alongside their independently launchable entry point.
func InspectStandalone(root *os.Root, descriptor, digest string) (CatalogTool, string) {
	if descriptor != "plugin.json" && descriptor != "app.json" {
		return CatalogTool{}, "invalid_descriptor"
	}
	row, issue := inspectCatalogEntry(root, "", descriptor)
	if issue == "" && (row.DescriptorSHA256 != digest || row.Delivery != "standalone") {
		return CatalogTool{}, "descriptor_changed"
	}
	return row, issue
}

// InspectNative checks a pinned directory without opening a store or granting execution.
func InspectNative(root *os.Root, descriptor, digest string) (CatalogTool, string) {
	if descriptor != "plugin.json" && descriptor != "app.json" {
		return CatalogTool{}, "invalid_descriptor"
	}
	row, issue := inspectCatalogEntry(root, "", descriptor)
	if issue == "" && (row.DescriptorSHA256 != digest || row.Runtime.Transport != "native-cli") {
		return CatalogTool{}, "descriptor_changed"
	}
	return row, issue
}

func inspectCatalogEntry(root *os.Root, name, descriptor string) (CatalogTool, string) {
	row := CatalogTool{Directory: name, Capabilities: []CatalogCapability{}}
	raw, err := catalogDocument(root, descriptor)
	if err != nil {
		return row, "tool_manifest_missing"
	}
	pkg, err := parseDescriptor(raw, descriptor, true)
	if identifier.MatchString(pkg.ID) {
		row.ID = pkg.ID
	}
	if err != nil {
		return row, "invalid_descriptor"
	}
	if !slices.Contains(pkg.Platforms, "windows-amd64") {
		return row, "unsupported_platform"
	}
	var extra struct {
		Optional   Dependencies     `json:"optional_dependencies"`
		Standalone *StandaloneEntry `json:"standalone"`
	}
	if json.Unmarshal(raw, &extra) != nil {
		return row, "invalid_descriptor"
	}
	seen := map[string]bool{pkg.ID: true}
	for _, dep := range pkg.Dependencies {
		seen[dep.ID] = true
	}
	for _, dep := range extra.Optional {
		if seen[dep.ID] || !identifier.MatchString(dep.ID) || !validDependencyConstraint(dep.Version) {
			return row, "invalid_dependency"
		}
		seen[dep.ID] = true
	}
	var caps, schema bytes.Buffer
	if !catalogIndex(root, "", pkg.Files, map[string]*bytes.Buffer{"capabilities.json": &caps, "config.schema.json": &schema}) {
		return row, "invalid_package_files"
	}
	if len(pkg.HTTPRoutes) > 0 && validateRouteDocuments(pkg, schema.Bytes(), caps.Bytes()) != nil {
		return row, "invalid_http_routes"
	}
	declarations, err := parseCapabilities(caps.Bytes(), pkg)
	if err != nil {
		return row, "invalid_capabilities"
	}
	for _, c := range declarations {
		row.Capabilities = append(row.Capabilities, CatalogCapability{c.ID, c.Implementation, c.Discoverable})
	}
	entry := pkg.Runtime.Entrypoint
	if (entry != "" && pkg.Files[entry] == "") || (entry == "" && (pkg.Runtime.Transport == "mcp-stdio" || pkg.Runtime.Transport == "http-adapter")) {
		return row, "invalid_entrypoint"
	}
	row.Delivery = "host_adapter"
	if pkg.Runtime.Transport == "unbound" {
		row.Delivery = "source_only"
	}
	if pkg.Runtime.Transport == "mcp-stdio" && entry == "runtime/main.py" {
		version, issue := catalogPython(root)
		if issue != "" {
			return row, issue
		}
		row.PythonVersion = version
	}
	if pkg.Runtime.Transport == "native-cli" {
		if descriptor == "app.json" {
			var app struct {
				Protocol  int               `json:"application_protocol"`
				IDs       []string          `json:"capability_ids"`
				Delegated map[string]string `json:"delegated_operations"`
			}
			if json.Unmarshal(raw, &app) != nil || app.Protocol != 1 || len(app.IDs) != len(declarations) {
				return row, "invalid_application_contract"
			}
			for _, c := range declarations {
				if !slices.Contains(app.IDs, c.ID) {
					return row, "invalid_application_contract"
				}
			}
			for op, target := range app.Delegated {
				if !capabilityID.MatchString(op) || slices.Contains(app.IDs, op) || target == pkg.ID || !seen[target] {
					return row, "invalid_application_contract"
				}
			}
		}
		s := extra.Standalone
		if s == nil || s.Mode != "cli" || s.Protocol != 1 || s.Entrypoint != entry || len(declarations) == 0 {
			return row, "invalid_native_contract"
		}
	}
	if s := extra.Standalone; s != nil {
		if (s.Mode != "desktop" && s.Mode != "cli" && s.Mode != "stdio") || pkg.Files[s.Entrypoint] == "" || !catalogExecutable(root, s.Entrypoint) {
			return row, "invalid_standalone"
		}
		row.Delivery = "standalone"
		row.Standalone = s
	}
	row.Version, row.Status, row.Runtime = pkg.Version, pkg.Status, pkg.Runtime
	row.Dependencies = append(Dependencies{}, pkg.Dependencies...)
	row.Optional = append(Dependencies{}, extra.Optional...)
	row.Permissions = append([]string{}, pkg.Permissions...)
	row.DescriptorSHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	return row, ""
}

// resolve excludes unresolved required chains, including cycles. Optional edges
// are evaluated after the required graph and only add diagnostics.
func (c *ToolCatalog) resolve() {
	byID := map[string]CatalogTool{}
	for _, row := range c.Tools {
		byID[row.ID] = row
	}
	const (
		visiting = 1
		valid    = 2
		failed   = 3
	)
	state := map[string]int{}
	var visit func(string) bool
	check := func(row CatalogTool, dep Dependency, optional bool) bool {
		other, ok := byID[dep.ID]
		issue := CatalogIssue{ID: row.ID, Directory: row.Directory, Dependency: dep.ID, Required: dep.Version, Installed: other.Version, Optional: optional}
		switch {
		case !ok:
			issue.Code = "dependency_missing"
		case !DependencyCompatible(dep.Version, other.Version):
			issue.Code = "dependency_incompatible"
		case state[dep.ID] == visiting:
			issue.Code = "dependency_cycle"
		case !visit(dep.ID):
			issue.Code = "dependency_unavailable"
		default:
			return true
		}
		c.Issues = append(c.Issues, issue)
		return false
	}
	visit = func(id string) bool {
		if state[id] != 0 {
			return state[id] == valid
		}
		state[id] = visiting
		row := byID[id]
		ok := true
		for _, dep := range row.Dependencies {
			if !check(row, dep, false) {
				ok = false
			}
		}
		state[id] = failed
		if ok {
			state[id] = valid
		}
		return ok
	}
	kept := c.Tools[:0]
	for _, row := range c.Tools {
		if visit(row.ID) {
			kept = append(kept, row)
		}
	}
	c.Tools = kept
	for _, row := range kept {
		for _, dep := range row.Optional {
			check(row, dep, true)
		}
	}
}
