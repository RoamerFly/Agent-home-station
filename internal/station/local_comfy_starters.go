package station

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/identity"
	"wechat-bot/internal/workspacefs"
)

//go:embed comfy_starters/registry.json comfy_starters/image/*.json comfy_starters/video/*.json
var localComfyStarters embed.FS

// Application callers with no personal file grant can still run the
// shipped templates. Read only embedded bytes, never an owner's edited copy.
func (s *localProjectTools) comfyPublicCatalog(ctx context.Context, fish string) (localComfyDeployment, []localComfyWorkflow, error) {
	dep, workflows, err := s.comfyShared(ctx, fish)
	if err != nil {
		return dep, nil, err
	}
	raw, err := localComfyStarters.ReadFile("comfy_starters/registry.json")
	var starter localComfyWorkflowRegistry
	if err != nil || localComfyStrictDecode(raw, &starter) != nil || starter.SchemaVersion != 1 || starter.ComfyVersion != comfyui.ReferenceVersion {
		return dep, nil, errLocalComfyWorkflowSetup
	}
	seen := map[string]bool{}
	for _, w := range workflows {
		seen[w.ID] = true
	}
	for _, item := range starter.Workflows {
		if err := ctx.Err(); err != nil {
			return dep, nil, err
		}
		if seen[item.ID] {
			continue
		}
		w, err := loadComfyGraph("comfy_starters", starter.ComfyVersion, item, true)
		if err != nil {
			return dep, nil, err
		}
		workflows = append(workflows, w)
		seen[item.ID] = true
	}
	return dep, workflows, nil
}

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
	base, err := workspacefs.EnsurePath(root)
	if err != nil {
		return err
	}
	defer base.Close()
	target := filepath.Join(root, localComfyWorkflowRegistryFile)
	registry := localComfyWorkflowRegistry{SchemaVersion: 1, ComfyVersion: comfyui.ReferenceVersion}
	if previous, err := localComfyReadRegular(target, localComfyWorkflowMaxJSON); err == nil {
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
		if err := installComfyStarter(base, item); err != nil {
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
	if len(data)+1 > localComfyWorkflowMaxJSON {
		return errors.New("工作流登记内容过大")
	}
	return writeComfyText(context.Background(), base, localComfyWorkflowRegistryFile, append(data, '\n'))
}

func installComfyStarter(base *os.Root, item localComfyWorkflowRecord) error {
	graph := filepath.FromSlash(item.Graph)
	parent, err := workspacefs.EnsureDirectory(base, filepath.Dir(graph))
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(graph)
	if _, err := parent.Lstat(name); !os.IsNotExist(err) {
		return err
	}
	data, err := localComfyStarters.ReadFile("comfy_starters/" + filepath.ToSlash(graph))
	if err != nil || localComfyDigest(data) != item.SHA256 {
		return errors.New("ComfyUI 模板校验失败")
	}
	file, err := parent.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

// Both migrations validate a unique staged graph under the pinned parent.
// An existing user file (including a stale .new file) must never be used for staging.
func promoteComfyStarter(root string, next localComfyWorkflowRecord, data []byte) error {
	graph := filepath.FromSlash(next.Graph)
	dir := filepath.Dir(graph)
	parent, err := workspacefs.OpenPath(filepath.Join(root, dir))
	if err != nil {
		return err
	}
	defer parent.Close()
	tmp := "starter-" + identity.RandomToken() + ".json"
	if err := writeComfyText(context.Background(), parent, tmp, data); err != nil {
		return err
	}
	defer parent.Remove(tmp)
	next.Graph = filepath.ToSlash(filepath.Join(dir, tmp))
	if _, err := localComfyBuildWorkflow(root, comfyui.ReferenceVersion, next); err != nil {
		return err
	}
	return parent.Rename(tmp, filepath.Base(graph))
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
	if err := promoteComfyStarter(root, next, []byte(updated)); err != nil {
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
	current, err := localComfyReadRegular(path, localComfyWorkflowMaxJSON)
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
		if err := promoteComfyStarter(root, next, updated); err != nil {
			return false, err
		}
	}
	if _, err := localComfyBuildWorkflow(root, comfyui.ReferenceVersion, next); err != nil {
		return false, err
	}
	return true, nil
}
