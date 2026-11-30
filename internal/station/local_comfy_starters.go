package station

import (
	"embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/comfyui"
)

//go:embed comfy_starters/registry.json comfy_starters/image/*.json comfy_starters/video/*.json
var localComfyStarters embed.FS

// Install and refresh unchanged bundled templates. User-edited graphs win.
func localComfyInstallStarters(root string) error {
	raw, err := localComfyStarters.ReadFile("comfy_starters/registry.json")
	if err != nil {
		return err
	}
	var starter localComfyWorkflowRegistry
	if err := localComfyStrictDecode(raw, &starter); err != nil {
		return err
	}
	if starter.ComfyVersion != comfyui.ReferenceVersion {
		return errors.New("ComfyUI 模板版本不匹配")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	if !localComfySafeDirectory(root) {
		return errors.New("ComfyUI 工作流目录无效")
	}
	target := filepath.Join(root, localComfyWorkflowRegistryFile)
	registry := localComfyWorkflowRegistry{SchemaVersion: 1, ComfyVersion: comfyui.ReferenceVersion}
	if previous, err := os.ReadFile(target); err == nil {
		if err := localComfyStrictDecode(previous, &registry); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if registry.SchemaVersion != 1 || registry.ComfyVersion != comfyui.ReferenceVersion {
		return errors.New("现有 ComfyUI 工作流登记版本无效")
	}
	seen := make(map[string]int, len(registry.Workflows))
	for i, item := range registry.Workflows {
		seen[item.ID] = i + 1
	}
	changed := false
	for _, item := range starter.Workflows {
		if index := seen[item.ID]; index != 0 {
			migrated, err := localComfyMigrateStarter(root, registry.Workflows[index-1], item)
			if err != nil {
				return err
			}
			if migrated {
				registry.Workflows[index-1] = item
				changed = true
			}
			continue
		}
		if !localComfyGraphName(item.Graph) {
			return errors.New("ComfyUI 模板路径无效")
		}
		path := filepath.Join(root, filepath.FromSlash(item.Graph))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if !localComfySafeDirectory(filepath.Dir(path)) {
			return errors.New("ComfyUI 模板目录无效")
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			data, err := localComfyStarters.ReadFile("comfy_starters/" + strings.ReplaceAll(item.Graph, "\\", "/"))
			if err != nil || localComfyDigest(data) != item.SHA256 {
				return errors.New("ComfyUI 模板校验失败")
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if _, err := localComfyBuildWorkflow(root, comfyui.ReferenceVersion, item); err != nil {
			continue
		} // user-owned file wins
		registry.Workflows = append(registry.Workflows, item)
		changed = true
	}
	for i, item := range registry.Workflows {
		if seen[item.ID] == 0 {
			continue
		}
		// These two older personal H3 recipes were registered outside the
		// bundled catalog. Refresh only a graph whose bytes still match its
		// registry entry; an edited personal graph remains the owner's work.
		if item.ID != "h3-image-reference-to-video" && item.ID != "h3-image-to-video-singularity" {
			continue
		}
		updated, err := localComfyMigrateLegacyH3(root, item)
		if err != nil {
			return err
		}
		if updated.SHA256 != item.SHA256 {
			registry.Workflows[i] = updated
			changed = true
		}
	}
	if !changed {
		return nil
	}
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return err
	}
	tmp := target + ".new"
	if err := os.WriteFile(tmp, append(data, '\n'), 0600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, target)
}

func localComfyMigrateLegacyH3(root string, item localComfyWorkflowRecord) (localComfyWorkflowRecord, error) {
	if !localComfyGraphName(item.Graph) {
		return item, nil
	}
	path := filepath.Join(root, filepath.FromSlash(item.Graph))
	current, err := localComfyReadRegular(path, localComfyWorkflowMaxJSON)
	if err != nil {
		return item, nil
	}
	aliases := map[string]string{
		"Minimax-h3_Singularity_ref2va_v2_pruned_int8-参考视频模型.safetensors": "Minimax-h3_Singularity_ref2va_v2_pruned_int8-参考视频模型-内审未知.safetensors",
		"qwen3vl_32b_minimax_h3_nvfp4_awq.safetensors":                    "qwen3vl_32b_minimax_h3_nvfp4_awq-文本编码器-视频理解-不独立审查.safetensors",
		"qwen3vl_32b_minimax_h3_nvfp4_awq-文本编码器-文本理解-不独立审查.safetensors":   "qwen3vl_32b_minimax_h3_nvfp4_awq-文本编码器-视频理解-不独立审查.safetensors",
		"minimax_h3_video_vae_int8_convrot-解码VAE-视频VAE-视频解码.safetensors":  "minimax_h3_video_vae_int8_convrot-解码VAE-视频VAE-视频解码-不独立审查.safetensors",
		"minimax_h3_audio_vae_fp32-解码VAE-视频VAE-视频解码.safetensors":          "minimax_h3_audio_vae_fp32-解码VAE-视频VAE-视频解码-不独立审查.safetensors",
	}
	if localComfyDigest(current) != item.SHA256 {
		old := string(current)
		for before, after := range aliases {
			old = strings.ReplaceAll(old, after, before)
		}
		if localComfyDigest([]byte(old)) == item.SHA256 {
			item.SHA256 = localComfyDigest(current)
		}
		return item, nil
	}
	updated := string(current)
	for old, next := range aliases {
		updated = strings.ReplaceAll(updated, old, next)
	}
	if updated == string(current) {
		return item, nil
	}
	next := item
	next.SHA256 = localComfyDigest([]byte(updated))
	tmp := path + ".new.json"
	if err := os.WriteFile(tmp, []byte(updated), 0600); err != nil {
		return item, err
	}
	defer os.Remove(tmp)
	validation := next
	validation.Graph = filepath.ToSlash(filepath.Join(filepath.Dir(item.Graph), filepath.Base(tmp)))
	// Validate the exact bytes before promoting them into the live registry.
	if _, err := localComfyBuildWorkflow(root, comfyui.ReferenceVersion, validation); err != nil {
		return item, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return item, err
	}
	return next, nil
}

func localComfyMigrateStarter(root string, previous, next localComfyWorkflowRecord) (bool, error) {
	if next.ID != previous.ID || next.Graph != previous.Graph || previous.SHA256 == next.SHA256 {
		return false, nil
	}
	path := filepath.Join(root, filepath.FromSlash(previous.Graph))
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false, nil
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	digest := localComfyDigest(current)
	if digest != previous.SHA256 && digest != next.SHA256 {
		return false, nil
	}
	if digest == previous.SHA256 {
		updated, err := localComfyStarters.ReadFile("comfy_starters/" + next.Graph)
		if err != nil || localComfyDigest(updated) != next.SHA256 {
			return false, errors.New("ComfyUI 图生视频模板校验失败")
		}
		file, err := os.CreateTemp(filepath.Dir(path), "comfy-starter-migrate-*.json")
		if err != nil {
			return false, err
		}
		tmp := file.Name()
		defer os.Remove(tmp)
		if _, err := file.Write(updated); err != nil {
			_ = file.Close()
			return false, err
		}
		if err := file.Close(); err != nil {
			return false, err
		}
		validation := next
		validation.Graph = filepath.ToSlash(filepath.Join(filepath.Dir(next.Graph), filepath.Base(tmp)))
		if _, err := localComfyBuildWorkflow(root, comfyui.ReferenceVersion, validation); err != nil {
			return false, err
		}
		if err := os.Rename(tmp, path); err != nil {
			return false, err
		}
	}
	if _, err := localComfyBuildWorkflow(root, comfyui.ReferenceVersion, next); err != nil {
		return false, err
	}
	return true, nil
}
