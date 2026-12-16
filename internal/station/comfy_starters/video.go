// Package starters lets standalone applications use the exact bundled recipe
// and parameter declarations without linking the station or reading its data.
package starters

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/strictjson"
)

//go:embed registry.json
var catalog []byte

//go:embed video/h3-text-to-video.json
var h3 []byte

type Parameter struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Kind      string `json:"kind"`
	Minimum   *int64 `json:"minimum,omitempty"`
	Maximum   *int64 `json:"maximum,omitempty"`
	MaxLength int    `json:"max_length,omitempty"`
	Default   any    `json:"default,omitempty"`
}
type target struct {
	Parameter
	Node  string `json:"node"`
	Input string `json:"input"`
}
type Video struct {
	ID       string      `json:"id"`
	Label    string      `json:"label"`
	Kind     string      `json:"output_kind"`
	Params   []Parameter `json:"parameters"`
	SaveNode string      `json:"-"`
	Digest   string      `json:"-"`
	targets  map[string]target
}

func TextVideo() (Video, error) {
	var registry struct {
		Workflows []struct {
			ID, Label, Graph, SHA256 string
			SaveNode                 string `json:"save_node"`
			Parameters               []target
		}
	}
	var graph map[string]struct{ Inputs map[string]any }
	invalid := errors.New("内置视频工作流与清单不匹配")
	if json.Unmarshal(catalog, &registry) != nil || json.Unmarshal(h3, &graph) != nil {
		return Video{}, invalid
	}
	for _, r := range registry.Workflows {
		if r.ID != "h3-text-to-video" {
			continue
		}
		if r.Graph != "video/h3-text-to-video.json" || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256(h3)) {
			return Video{}, invalid
		}
		v := Video{ID: r.ID, Label: r.Label, Kind: "video", SaveNode: r.SaveNode, Digest: r.SHA256, targets: map[string]target{}}
		for _, p := range r.Parameters {
			value, ok := graph[p.Node].Inputs[p.Input]
			if !ok || p.Node == r.SaveNode || v.targets[p.ID].ID != "" {
				return Video{}, invalid
			}
			switch p.Kind {
			case "integer":
				if p.Minimum == nil || p.Maximum == nil {
					return Video{}, invalid
				}
				p.Default = value
			case "string":
				if p.ID != "prompt" || p.MaxLength < 1 {
					return Video{}, invalid
				}
			default:
				return Video{}, invalid
			}
			v.targets[p.ID] = p
			v.Params = append(v.Params, p.Parameter)
		}
		return v, nil
	}
	return Video{}, invalid
}

// Only author-controlled text and declared scalar parameters are patchable.
// The graph, model paths and SaveVideo target never come from the caller.
func (v Video) Prepare(id string, inputs map[string]json.RawMessage) (comfyui.Prepared, error) {
	var empty comfyui.Prepared
	var graph map[string]map[string]any
	if v.Digest != fmt.Sprintf("%x", sha256.Sum256(h3)) || json.Unmarshal(h3, &graph) != nil || inputs["prompt"] == nil {
		return empty, errors.New("请选择工作流并填写画面描述")
	}
	for key, raw := range inputs {
		p, ok := v.targets[key]
		if !ok {
			return empty, errors.New("包含未登记的视频参数")
		}
		val, err := strictjson.Decode(raw)
		bad := fmt.Errorf("请核对生成参数「%s」", p.Label)
		if err != nil {
			return empty, bad
		}
		switch p.Kind {
		case "integer":
			n, ok := val.(json.Number)
			if !ok {
				return empty, bad
			}
			i, e := n.Int64()
			if e != nil || i < *p.Minimum || i > *p.Maximum {
				return empty, bad
			}
		case "string":
			text, ok := val.(string)
			if !ok || strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > p.MaxLength || strings.ContainsRune(text, 0) {
				return empty, bad
			}
		default:
			return empty, bad
		}
		graph[p.Node]["inputs"].(map[string]any)[p.Input] = val
	}
	raw, err := json.Marshal(graph)
	if err != nil {
		return empty, err
	}
	ref, err := comfyui.NewJobRef(id, v.SaveNode)
	if err != nil {
		return empty, err
	}
	return comfyui.PrepareMP4(raw, fmt.Sprintf("%x", sha256.Sum256(raw)), ref)
}
