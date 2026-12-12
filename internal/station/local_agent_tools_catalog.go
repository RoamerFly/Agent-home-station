package station

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/workspacefs"
)

const localAgentRateSource = "https://www.boc.cn/sourcedb/whpj/"

type localAgentTool struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Entry    string   `json:"entry"`
	Script   string   `json:"script,omitempty"`
	Scripts  []string `json:"scripts,omitempty"`
	Readme   string   `json:"readme,omitempty"`
	Usage    string   `json:"usage,omitempty"`
	Source   string   `json:"source_url,omitempty"`
	Currency []string `json:"currencies,omitempty"`
}

func agentToolLeaf(name string) bool {
	return len(name) <= 160 && filepath.IsLocal(name) && name != "." &&
		!strings.ContainsAny(name, "/\\:\x00") && strings.TrimRight(name, ". ") == name
}

func readAgentToolText(root *os.Root, name string, limit int64) (string, error) {
	if !agentToolLeaf(name) {
		return "", os.ErrInvalid
	}
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", os.ErrInvalid
	}
	f, err := workspacefs.OpenRegular(root, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > limit || !utf8.Valid(data) {
		return "", os.ErrInvalid
	}
	return strings.TrimPrefix(string(data), "\ufeff"), nil
}

func (s *localAgentToolService) manifestRoot() (*os.Root, error) {
	return workspacefs.OpenPath(filepath.Join(s.root, "manifests"))
}

func (s *localAgentToolService) readTool(manifests *os.Root, id string, detail bool) (localAgentTool, error) {
	var manifest localAgentTool
	if !agentToolLeaf(id) {
		return manifest, os.ErrNotExist
	}
	data, err := readAgentToolText(manifests, id+".json", 64<<10)
	if err != nil {
		return manifest, err
	}
	entry := "projects/" + id
	if json.Unmarshal([]byte(data), &manifest) != nil || manifest.ID != id ||
		filepath.ToSlash(manifest.Entry) != entry || strings.TrimSpace(manifest.Name) == "" {
		return manifest, os.ErrInvalid
	}
	tool := localAgentTool{ID: id, Name: manifest.Name, Entry: entry, Usage: manifest.Usage}
	project, err := workspacefs.OpenPath(filepath.Join(s.root, filepath.FromSlash(entry)))
	if err != nil {
		return tool, err
	}
	defer project.Close()
	directory, err := workspacefs.OpenDirectory(project, ".")
	if err != nil {
		return tool, err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return tool, err
	}
	for _, file := range entries {
		name := file.Name()
		if file.Type().IsRegular() && agentToolLeaf(name) && strings.EqualFold(filepath.Ext(name), ".py") {
			tool.Scripts = append(tool.Scripts, name)
		}
	}
	slices.Sort(tool.Scripts)
	if len(tool.Scripts) > 0 {
		tool.Script = tool.Scripts[0]
		for _, name := range []string{manifest.Script, "main.py", id + ".py"} {
			if slices.Contains(tool.Scripts, name) {
				tool.Script = name
				break
			}
		}
	}
	// This adapter creates inputs for the existing offline rate tool. A
	// manifest cannot grant network access or select a URL for the host.
	if id == "official-rate" && tool.Script == "rate.py" && manifest.Source == localAgentRateSource {
		tool.Source = localAgentRateSource
		tool.Currency = []string{"USD", "EUR"}
	}
	if detail {
		for _, name := range []string{manifest.Readme, "README.md", "README.txt"} {
			text, err := readAgentToolText(project, name, 64<<10)
			if err == nil {
				tool.Readme = text
				break
			}
		}
	}
	return tool, nil
}

func (s *localAgentToolService) catalog() ([]localAgentTool, int, error) {
	tools := []localAgentTool{}
	manifests, err := s.manifestRoot()
	if errors.Is(err, os.ErrNotExist) {
		return tools, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer manifests.Close()
	directory, err := workspacefs.OpenDirectory(manifests, ".")
	if err != nil {
		return nil, 0, err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return nil, 0, err
	}
	skipped := 0
	for _, file := range entries {
		id, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok {
			continue
		}
		tool, err := s.readTool(manifests, id, false)
		if err != nil {
			skipped++
			continue
		}
		tools = append(tools, tool)
	}
	slices.SortFunc(tools, func(a, b localAgentTool) int { return strings.Compare(a.ID, b.ID) })
	return tools, skipped, nil
}
