// Package workflow validates owner-approved ComfyUI graphs and typed inputs.
package workflow

// Workflow graphs may be installed by the owner or authored in the fish home.
// Each job still pins the exact graph and saves output into its own job scope.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/workspacefs"
)

const (
	RegistryFile = "registry.json"
	MaxJSON      = 4 << 20
	maxOutputs   = 16
)

var workflowID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var nodeID = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,96}$`)
var inputID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
var graphFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.json$`)

func GraphName(name string) bool {
	parts := strings.Split(filepath.ToSlash(name), "/")
	if len(parts) < 1 || len(parts) > 3 {
		return false
	}
	for i, part := range parts {
		if i == len(parts)-1 {
			if !graphFile.MatchString(part) {
				return false
			}
		} else if !workflowID.MatchString(part) {
			return false
		}
	}
	return true
}

// Workflow is a registered, immutable recipe.  The unexported
// graphPath and parameter targets are intentionally absent from tool views.
type Workflow struct {
	ID          string
	Label       string
	Version     string
	Digest      string
	SaveNode    string
	OutputKind  string
	Fingerprint string
	graphPath   string
	source      fs.ReadFileFS
	Parameters  []Parameter `json:"-"`
}

type Parameter struct {
	ID        string
	Label     string
	Kind      string
	Required  bool
	Min       *float64
	Max       *float64
	MaxLength int
	Choices   []string
	node      string
	Input     string `json:"-"`
}

// View is safe to put in project-tool discovery metadata.
// It omits node/input bindings, raw graph data, paths, and model references.
type View struct {
	ID          string          `json:"id"`
	Label       string          `json:"label"`
	Version     string          `json:"comfyui_version"`
	Fingerprint string          `json:"fingerprint"`
	OutputKind  string          `json:"output_kind"`
	Parameters  []ParameterView `json:"parameters"`
}

type ParameterView struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Kind      string   `json:"kind"`
	Required  bool     `json:"required,omitempty"`
	Min       *float64 `json:"minimum,omitempty"`
	Max       *float64 `json:"maximum,omitempty"`
	MaxLength int      `json:"max_length,omitempty"`
	Choices   []string `json:"enum,omitempty"`
}

type Registry struct {
	SchemaVersion int      `json:"schema_version"`
	ComfyVersion  string   `json:"comfyui_version"`
	Workflows     []Record `json:"workflows"`
}

type Record struct {
	ID         string            `json:"id"`
	Label      string            `json:"label"`
	Graph      string            `json:"graph"`
	SHA256     string            `json:"sha256"`
	SaveNode   string            `json:"save_node"`
	Parameters []ParameterRecord `json:"parameters"`
}

type ParameterRecord struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Kind      string   `json:"kind"`
	Required  bool     `json:"required,omitempty"`
	Minimum   *float64 `json:"minimum,omitempty"`
	Maximum   *float64 `json:"maximum,omitempty"`
	MaxLength int      `json:"max_length,omitempty"`
	Enum      []string `json:"enum,omitempty"`
	Node      string   `json:"node"`
	Input     string   `json:"input"`
}

// Load reads a host-private, version-pinned registration.
// root is supplied by the host deployment and must never point into Agent home.
func Load(root string) ([]Workflow, error) {
	if !SafeDirectory(root) {
		return nil, errors.New("station_comfy_workflow_registry_unavailable")
	}
	raw, err := ReadRegular(filepath.Join(root, RegistryFile), MaxJSON)
	if err != nil {
		return nil, errors.New("station_comfy_workflow_registry_unavailable")
	}
	return load(root, raw, nil)
}

func LoadEmbedded(source fs.ReadFileFS) ([]Workflow, error) {
	raw, err := source.ReadFile(RegistryFile)
	if err != nil {
		return nil, err
	}
	return load(".", raw, source)
}

func load(root string, raw []byte, source fs.ReadFileFS) ([]Workflow, error) {
	var registry Registry
	if err := StrictDecode(raw, &registry); err != nil || registry.SchemaVersion != 1 || registry.ComfyVersion != comfyui.ReferenceVersion || len(registry.Workflows) == 0 || len(registry.Workflows) > 64 {
		return nil, errors.New("station_comfy_workflow_registry_invalid")
	}
	workflows := make([]Workflow, 0, len(registry.Workflows))
	seen := map[string]bool{}
	for _, record := range registry.Workflows {
		if seen[record.ID] {
			return nil, errors.New("station_comfy_workflow_registry_invalid")
		}
		workflow, err := LoadGraph(root, registry.ComfyVersion, record, source)
		if err != nil {
			return nil, err
		}
		seen[workflow.ID] = true
		workflows = append(workflows, workflow)
	}
	sort.Slice(workflows, func(i, j int) bool { return workflows[i].ID < workflows[j].ID })
	return workflows, nil
}

func Build(root, version string, record Record) (Workflow, error) {
	return LoadGraph(root, version, record, nil)
}

func LoadGraph(root, version string, record Record, source fs.ReadFileFS) (Workflow, error) {
	if !workflowID.MatchString(record.ID) || !validDisplay(record.Label, 96) || !GraphName(record.Graph) ||
		!validHex(record.SHA256, 64) || !nodeID.MatchString(record.SaveNode) || len(record.Parameters) > 32 {
		return Workflow{}, errors.New("station_comfy_workflow_registry_invalid")
	}
	graphPath := filepath.Join(root, record.Graph)
	if rel, err := filepath.Rel(root, graphPath); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return Workflow{}, errors.New("station_comfy_workflow_registry_invalid")
	}
	raw, err := comfyGraphBytes(graphPath, source)
	if err != nil || Digest(raw) != record.SHA256 {
		return Workflow{}, errors.New("station_comfy_workflow_approval_invalid")
	}
	graph, err := decodeGraph(raw)
	outputKind := outputKind(graph, record.SaveNode)
	if err != nil || outputKind == "" || !outputBounded(graph) {
		return Workflow{}, errors.New("station_comfy_workflow_approval_invalid")
	}
	parameters := make([]Parameter, 0, len(record.Parameters))
	seenID, seenTarget := map[string]bool{}, map[string]bool{}
	for _, item := range record.Parameters {
		parameter, err := buildParameter(graph, item)
		if err != nil || seenID[parameter.ID] || seenTarget[parameter.node+"\x00"+parameter.Input] {
			return Workflow{}, errors.New("station_comfy_workflow_registry_invalid")
		}
		seenID[parameter.ID] = true
		seenTarget[parameter.node+"\x00"+parameter.Input] = true
		parameters = append(parameters, parameter)
	}
	if !outputBoundedWithParameters(graph, parameters) {
		return Workflow{}, errors.New("station_comfy_workflow_registry_invalid")
	}
	workflow := Workflow{ID: record.ID, Label: record.Label, Version: version, Digest: record.SHA256, SaveNode: record.SaveNode, OutputKind: outputKind, graphPath: graphPath, source: source, Parameters: parameters}
	workflow.Fingerprint = fingerprint(workflow)
	return workflow, nil
}

func Views(workflows []Workflow) []View {
	views := make([]View, 0, len(workflows))
	for _, workflow := range workflows {
		views = append(views, workflow.View())
	}
	return views
}

func (w Workflow) View() View {
	view := View{ID: w.ID, Label: w.Label, Version: w.Version, Fingerprint: w.Fingerprint, OutputKind: w.OutputKind, Parameters: make([]ParameterView, 0, len(w.Parameters))}
	for _, p := range w.Parameters {
		view.Parameters = append(view.Parameters, ParameterView{ID: p.ID, Label: p.Label, Kind: p.Kind, Required: p.Required, Min: p.Min, Max: p.Max, MaxLength: p.MaxLength, Choices: append([]string(nil), p.Choices...)})
	}
	return view
}

func comfyGraphBytes(path string, source fs.ReadFileFS) ([]byte, error) {
	if source != nil {
		return source.ReadFile(filepath.ToSlash(path))
	}
	return ReadRegular(path, MaxJSON)
}

// Prepare patches only host-approved scalar locations and returns raw Comfy
// API graph JSON.  Digest identifies the immutable approved source graph.
func (w Workflow) Prepare(inputs map[string]json.RawMessage) ([]byte, string, error) {
	raw, err := comfyGraphBytes(w.graphPath, w.source)
	if err != nil || Digest(raw) != w.Digest {
		return nil, "", errors.New("station_comfy_workflow_approval_changed")
	}
	graph, err := decodeGraph(raw)
	if err != nil || outputKind(graph, w.SaveNode) != w.OutputKind || w.OutputKind == "" {
		return nil, "", errors.New("station_comfy_workflow_approval_changed")
	}
	if inputs == nil {
		inputs = map[string]json.RawMessage{}
	}
	allowed := make(map[string]Parameter, len(w.Parameters))
	for _, parameter := range w.Parameters {
		allowed[parameter.ID] = parameter
	}
	for id := range inputs {
		if _, ok := allowed[id]; !ok {
			return nil, "", fmt.Errorf("station_comfy_parameter_unknown:%s", id)
		}
	}
	for _, parameter := range w.Parameters {
		rawValue, exists := inputs[parameter.ID]
		if !exists {
			if parameter.Required {
				return nil, "", fmt.Errorf("station_comfy_parameter_required:%s", parameter.ID)
			}
			continue
		}
		value, err := parameterValue(parameter, rawValue)
		if err != nil {
			return nil, "", fmt.Errorf("station_comfy_parameter_invalid:%s", parameter.ID)
		}
		node, _ := graph[parameter.node].(map[string]any)
		nodeInputs, _ := node["inputs"].(map[string]any)
		if node == nil || nodeInputs == nil || !safeBuiltinInput(node["class_type"], parameter.Input, parameter.Kind) {
			return nil, "", errors.New("station_comfy_workflow_approval_changed")
		}
		nodeInputs[parameter.Input] = value
	}
	if !outputBounded(graph) {
		return nil, "", errors.New("station_comfy_parameter_output_limit")
	}
	patched, err := json.Marshal(graph)
	if err != nil || len(patched) == 0 || len(patched) > MaxJSON {
		return nil, "", errors.New("station_comfy_workflow_encode_failed")
	}
	// `Digest` is verified before mutation.  The returned digest binds this
	// exact, typed patch for comfyui.Prepare; Fingerprint keeps the immutable
	// owner approval/spec identity in the durable host job.
	return patched, Digest(patched), nil
}

func buildParameter(graph map[string]any, item ParameterRecord) (Parameter, error) {
	p := Parameter{ID: item.ID, Label: item.Label, Kind: item.Kind, Required: item.Required, Min: item.Minimum, Max: item.Maximum, MaxLength: item.MaxLength, Choices: append([]string(nil), item.Enum...), node: item.Node, Input: item.Input}
	if !workflowID.MatchString(p.ID) || !validDisplay(p.Label, 96) || !nodeID.MatchString(p.node) || !inputID.MatchString(p.Input) || !safeBuiltinInput(class(graph, p.node), p.Input, p.Kind) {
		return Parameter{}, errors.New("invalid parameter")
	}
	if (p.Min != nil && (!Finite(*p.Min))) || (p.Max != nil && (!Finite(*p.Max))) || (p.Min != nil && p.Max != nil && *p.Min > *p.Max) {
		return Parameter{}, errors.New("invalid range")
	}
	if p.Kind == "image" {
		if p.Min != nil || p.Max != nil || len(p.Choices) != 0 || p.MaxLength < 0 || p.MaxLength > 256 {
			return Parameter{}, errors.New("invalid image")
		}
	} else if p.Kind == "string" {
		if p.MaxLength < 1 || p.MaxLength > 8192 || p.Min != nil || p.Max != nil {
			return Parameter{}, errors.New("invalid string")
		}
		for _, choice := range p.Choices {
			if !validDisplay(choice, p.MaxLength) {
				return Parameter{}, errors.New("invalid enum")
			}
		}
	} else if p.Kind == "integer" || p.Kind == "number" {
		if p.MaxLength != 0 || len(p.Choices) != 0 {
			return Parameter{}, errors.New("invalid numeric")
		}
		if p.Kind == "integer" && ((p.Min != nil && math.Trunc(*p.Min) != *p.Min) || (p.Max != nil && math.Trunc(*p.Max) != *p.Max)) {
			return Parameter{}, errors.New("invalid integer range")
		}
	} else if p.Kind == "boolean" {
		if p.Min != nil || p.Max != nil || p.MaxLength != 0 || len(p.Choices) != 0 {
			return Parameter{}, errors.New("invalid boolean")
		}
	} else {
		return Parameter{}, errors.New("invalid kind")
	}
	node, _ := graph[p.node].(map[string]any)
	nodeInputs, _ := node["inputs"].(map[string]any)
	if node == nil || nodeInputs == nil {
		return Parameter{}, errors.New("missing target")
	}
	if _, exists := nodeInputs[p.Input]; !exists {
		return Parameter{}, errors.New("missing target input")
	}
	return p, nil
}

func parameterValue(p Parameter, raw json.RawMessage) (any, error) {
	decoded, err := strictjson.Decode(raw)
	if err != nil {
		return nil, err
	}
	switch p.Kind {
	case "image":
		value, ok := decoded.(string)
		if !ok || value == "" || len(value) > 256 || strings.ContainsAny(value, "/\\:") || value == "." || value == ".." || !validDisplay(value, 256) {
			return nil, errors.New("bad image name")
		}
		return value, nil
	case "string":
		value, ok := decoded.(string)
		if !ok || !validDisplay(value, p.MaxLength) {
			return nil, errors.New("bad string")
		}
		if len(p.Choices) > 0 && !contains(p.Choices, value) {
			return nil, errors.New("not enum")
		}
		return value, nil
	case "boolean":
		value, ok := decoded.(bool)
		if !ok {
			return nil, errors.New("bad boolean")
		}
		return value, nil
	case "integer":
		number, ok := decoded.(json.Number)
		if !ok || strings.ContainsAny(number.String(), ".eE") {
			return nil, errors.New("bad integer")
		}
		value, err := strconv.ParseInt(number.String(), 10, 64)
		if err != nil || !inRange(float64(value), p.Min, p.Max) {
			return nil, errors.New("out of range")
		}
		return value, nil
	case "number":
		number, ok := decoded.(json.Number)
		if !ok {
			return nil, errors.New("bad number")
		}
		value, err := strconv.ParseFloat(number.String(), 64)
		if err != nil || !Finite(value) || !inRange(value, p.Min, p.Max) {
			return nil, errors.New("out of range")
		}
		return value, nil
	}
	return nil, errors.New("bad kind")
}

func decodeGraph(raw []byte) (map[string]any, error) {
	value, err := strictjson.Decode(raw)
	graph, ok := value.(map[string]any)
	if err != nil || !ok {
		return nil, errors.New("graph invalid")
	}
	return graph, nil
}
func class(graph map[string]any, node string) any {
	item, _ := graph[node].(map[string]any)
	return item["class_type"]
}
func outputKind(graph map[string]any, id string) string {
	item, _ := graph[id].(map[string]any)
	inputs, _ := item["inputs"].(map[string]any)
	switch item["class_type"] {
	case "SaveImage":
		if _, ok := inputs["images"]; ok {
			return "image"
		}
	case "SaveVideo":
		if _, ok := inputs["video"]; ok {
			return "video"
		}
	}
	return ""
}
func safeBuiltinInput(class any, input, kind string) bool {
	switch class {
	case "LoadImage":
		return input == "image" && kind == "image"
	case "CheckpointLoaderSimple":
		return input == "ckpt_name" && kind == "string"
	case "CLIPTextEncode":
		return input == "text" && kind == "string"
	case "KSampler":
		return (input == "seed" || input == "steps") && kind == "integer" ||
			(input == "cfg" || input == "denoise") && kind == "number" ||
			(input == "sampler_name" || input == "scheduler") && kind == "string"
	case "EmptyHunyuanLatentVideo":
		return (input == "width" || input == "height" || input == "length") && kind == "integer"
	case "CreateVideo":
		return input == "fps" && kind == "number"
	case "EmptyLatentImage":
		return (input == "width" || input == "height" || input == "batch_size") && kind == "integer"
	case "EmptyImage":
		return (input == "width" || input == "height" || input == "batch_size" || input == "color") && kind == "integer"
	case "SaveImage", "SaveVideo":
		return false // The host assigns the output filename for each job.
	}
	// Custom ComfyUI nodes expose their own scalar inputs. The owner may bind
	// those inputs in a personal workflow instead of waiting for a Go release.
	name, ok := class.(string)
	return ok && name != "" && input != "filename_prefix" && input != "output_dir"
}
func outputBounded(graph map[string]any) bool {
	for _, item := range graph {
		node, _ := item.(map[string]any)
		inputs, _ := node["inputs"].(map[string]any)
		if node["class_type"] == "EmptyImage" || node["class_type"] == "EmptyLatentImage" {
			count, ok := integer(inputs["batch_size"])
			if !ok || count < 1 || count > maxOutputs {
				return false
			}
		}
		if node["class_type"] == "EmptyHunyuanLatentVideo" {
			count, countOK := integer(inputs["batch_size"])
			width, widthOK := integer(inputs["width"])
			height, heightOK := integer(inputs["height"])
			frames, framesOK := integer(inputs["length"])
			if !countOK || !widthOK || !heightOK || !framesOK || count != 1 ||
				width <= 0 || width%16 != 0 || height <= 0 || height%16 != 0 || frames < 1 || (frames-1)%4 != 0 {
				return false
			}
		}
	}
	return true
}

func integer(value any) (int64, bool) {
	switch value := value.(type) {
	case json.Number:
		parsed, err := strconv.ParseInt(value.String(), 10, 64)
		return parsed, err == nil
	case int64:
		return value, true
	case int:
		return int64(value), true
	}
	return 0, false
}
func outputBoundedWithParameters(graph map[string]any, params []Parameter) bool {
	for _, p := range params {
		if p.Input == "batch_size" {
			if p.Max == nil || *p.Max > maxOutputs {
				return false
			}
		}
	}
	return outputBounded(graph)
}
func inRange(value float64, min, max *float64) bool {
	return (min == nil || value >= *min) && (max == nil || value <= *max)
}
func Finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }
func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
func Digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func fingerprint(w Workflow) string {
	type canonical struct {
		ID, Label, Version, Digest, SaveNode string
		Parameters                           []Parameter
	}
	raw, _ := json.Marshal(canonical{w.ID, w.Label, w.Version, w.Digest, w.SaveNode, w.Parameters})
	return Digest(raw)
}
func StrictDecode(raw []byte, out any) error {
	value, err := strictjson.Decode(raw)
	if err != nil {
		return err
	}
	normalized, err := json.Marshal(value)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(strings.NewReader(string(normalized)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) == nil {
		return errors.New("trailing json")
	}
	return nil
}
func SafeDirectory(path string) bool {
	info, err := os.Lstat(path)
	return filepath.IsAbs(path) && filepath.Clean(path) == path && err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 && linkFree(path)
}
func ReadRegular(path string, limit int) ([]byte, error) {
	if limit <= 0 || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("regular file required")
	}
	parent, err := workspacefs.OpenPath(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	file, err := openComfyRegular(parent, filepath.Base(path))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, errors.New("file limit")
	}
	return data, nil
}
func linkFree(path string) bool {
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		parent := filepath.Dir(current)
		if parent == current {
			return true
		}
	}
}

func (w Workflow) GraphPath() string { return w.graphPath }
func (w Workflow) Bundled() bool     { return w.source != nil }
func validDisplay(value string, limit int) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit &&
		strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

func validHex(value string, size int) bool {
	return len(value) == size && strings.IndexFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'f' || r >= '0' && r <= '9')
	}) < 0
}

func openComfyRegular(parent *os.Root, name string) (*os.File, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	file, err := workspacefs.OpenRegular(parent, name)
	if err != nil {
		return nil, err
	}
	if actual, err := file.Stat(); err != nil || !os.SameFile(info, actual) {
		file.Close()
		return nil, os.ErrPermission
	}
	return file, nil
}
