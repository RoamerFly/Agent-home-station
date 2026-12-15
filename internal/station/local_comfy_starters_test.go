package station

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wechat-bot/internal/comfyui"
)

func TestComfyStarterWorkflowsLoadFromNestedHomeDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "workflows", "comfyui")
	if err := localComfyInstallStarters(root); err != nil {
		t.Fatal(err)
	}
	workflows, err := loadLocalComfyWorkflows(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(workflows) != 9 {
		t.Fatalf("got %d workflows", len(workflows))
	}
	graph, err := os.ReadFile(filepath.Join(root, "video", "h3-image-to-video.json"))
	if err != nil {
		t.Fatal(err)
	}
	var nodes map[string]struct {
		Class  string         `json:"class_type"`
		Inputs map[string]any `json:"inputs"`
	}
	if err := json.Unmarshal(graph, &nodes); err != nil {
		t.Fatal(err)
	}
	if nodes["5"].Class != "MiniMaxH3ImageToVideo" || nodes["5"].Inputs["first_frame"] == nil || nodes["5"].Inputs["ref_images.ref_image_0"] != nil {
		t.Fatal("image-to-video starter must anchor its first frame")
	}
	if nodes["1"].Inputs["unet_name"] != "minimax_h3_fl2va_pruned_int8_convrot-迁移版-文图生视频-内审未知.safetensors" {
		t.Fatal("image-to-video starter selected the wrong model")
	}
	if _, err := os.Stat(filepath.Join(root, "video", "h3-image-reference-to-video.json")); err != nil {
		t.Fatal("reference-to-video starter missing:", err)
	}
	if err := localComfyInstallStarters(root); err != nil {
		t.Fatal(err)
	}
	if localComfyGraphName("../escape.json") || localComfyGraphName("image/../escape.json") || !localComfyGraphName("image/workflow.json") {
		t.Fatal("graph path validation")
	}
}

func TestComfyStarterMigratesOnlyUnmodifiedOldImageVideoGraph(t *testing.T) {
	root := filepath.Join(t.TempDir(), "workflows", "comfyui")
	if err := os.MkdirAll(filepath.Join(root, "video"), 0700); err != nil {
		t.Fatal(err)
	}
	var registry localComfyWorkflowRegistry
	raw, _ := localComfyStarters.ReadFile("comfy_starters/registry.json")
	if err := json.Unmarshal(raw, &registry); err != nil {
		t.Fatal(err)
	}
	var imageVideo localComfyWorkflowRecord
	for _, item := range registry.Workflows {
		if item.ID == "h3-image-to-video" {
			imageVideo = item
			break
		}
	}
	currentGraph, err := localComfyStarters.ReadFile("comfy_starters/video/h3-image-to-video.json")
	if err != nil {
		t.Fatal(err)
	}
	oldGraph := []byte(strings.Replace(string(currentGraph), "迁移版-文图生视频-内审未知", "视频扩散-视频生成", 1))
	imageVideo.SHA256 = localComfyDigest(oldGraph)
	registry.Workflows = []localComfyWorkflowRecord{imageVideo}
	graphPath := filepath.Join(root, "video", "h3-image-to-video.json")
	if err := os.WriteFile(graphPath, oldGraph, 0600); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(registry)
	if err := os.WriteFile(filepath.Join(root, localComfyWorkflowRegistryFile), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := localComfyInstallStarters(root); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(graphPath)
	if err != nil || localComfyDigest(updated) == imageVideo.SHA256 {
		t.Fatal("unmodified old graph was not migrated", err)
	}
	workflows, err := loadLocalComfyWorkflows(root)
	if err != nil || len(workflows) != 9 {
		t.Fatalf("migrated workflows: %d, %v", len(workflows), err)
	}
}

func TestComfyStarterRepairsRegisteredLegacyH3ModelNames(t *testing.T) {
	root := filepath.Join(t.TempDir(), "comfyui")
	if err := os.MkdirAll(filepath.Join(root, "video"), 0700); err != nil {
		t.Fatal(err)
	}
	var bundled localComfyWorkflowRegistry
	raw, _ := localComfyStarters.ReadFile("comfy_starters/registry.json")
	if err := json.Unmarshal(raw, &bundled); err != nil {
		t.Fatal(err)
	}
	var custom localComfyWorkflowRecord
	for _, item := range bundled.Workflows {
		if item.ID == "h3-image-reference-to-video" {
			custom = item
			break
		}
	}
	custom.ID = "h3-image-to-video-singularity"
	custom.Graph = "video/h3-image-to-video-singularity.json"
	graph, _ := localComfyStarters.ReadFile("comfy_starters/video/h3-image-reference-to-video.json")
	old := strings.ReplaceAll(string(graph), "参考视频模型-内审未知", "参考视频模型")
	old = strings.ReplaceAll(old, "-文本编码器-文本理解-不独立审查", "")
	old = strings.ReplaceAll(old, "-解码VAE-视频VAE-视频解码-不独立审查", "-解码VAE-视频VAE-视频解码")
	custom.SHA256 = localComfyDigest([]byte(old))
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(custom.Graph)), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	registration := localComfyWorkflowRegistry{SchemaVersion: 1, ComfyVersion: comfyui.ReferenceVersion, Workflows: []localComfyWorkflowRecord{custom}}
	data, _ := json.Marshal(registration)
	if err := os.WriteFile(filepath.Join(root, localComfyWorkflowRegistryFile), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := localComfyInstallStarters(root); err != nil {
		t.Fatal(err)
	}
	registered, err := loadLocalComfyWorkflows(root)
	if err != nil || len(registered) != 10 {
		t.Fatalf("registered workflows: %d, %v", len(registered), err)
	}
	updated, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(custom.Graph)))
	if strings.Contains(string(updated), "参考视频模型.safetensors") || strings.Contains(string(updated), "qwen3vl_32b_minimax_h3_nvfp4_awq.safetensors") {
		t.Fatal("legacy H3 model references remain")
	}
}
