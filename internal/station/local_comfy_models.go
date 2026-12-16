package station

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"wechat-bot/internal/workspacefs"
)

func (s *localProjectTools) comfyModels(ctx context.Context, fish string, raw json.RawMessage) (string, error) {
	var in struct {
		Category string `json:"category"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
	}
	if strictLocalMemoryDecode(raw, &in) != nil || in.Offset < 0 || in.Limit < 0 {
		return "", errLocalComfyWorkflowSetup
	}
	if in.Category == "" {
		in.Category = "checkpoints"
	}
	if !comfyModelCategories[in.Category] {
		return "", errLocalComfyWorkflowSetup
	}
	if in.Limit == 0 {
		in.Limit = 100
	}
	view, err := s.readComfyDeployment()
	if err != nil || !view.Configured || view.Configuration == nil {
		return "", errLocalComfyWorkflowSetup
	}
	registration := view.Configuration
	_ = fish // Caller already checked the current fish grant and installed tool.
	roots := []string{filepath.Join(registration.Models, in.Category)}
	if registration.ModelLibrary != "" {
		for _, kind := range []string{"image", "video"} {
			roots = append(roots, filepath.Join(registration.ModelLibrary, kind, in.Category))
		}
	}
	rows := make([]map[string]string, 0)
	for _, root := range roots {
		pinned, err := workspacefs.OpenPath(root)
		if err != nil {
			continue
		}
		area := "built-in"
		if strings.HasPrefix(root, registration.ModelLibrary+string(os.PathSeparator)) {
			area = "model-library"
		}
		err = fs.WalkDir(workspacefs.FS(pinned), ".", func(path string, entry os.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if walkErr != nil {
				return walkErr
			}
			if path == "." {
				return nil
			}
			if strings.HasPrefix(entry.Name(), ".") || entry.Type()&os.ModeSymlink != 0 {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			if entry.Type().IsRegular() && comfyModelExtension(entry.Name()) {
				rows = append(rows, map[string]string{"name": path, "source": area})
			}
			return nil
		})
		pinned.Close()
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i]["name"] < rows[j]["name"] })
	in.Offset = min(in.Offset, len(rows))
	end := in.Offset + min(len(rows)-in.Offset, in.Limit)
	return localProcessJSON(map[string]any{"category": in.Category, "items": rows[in.Offset:end], "total": len(rows), "limit": in.Limit, "offset": in.Offset, "next_offset": end, "has_more": end < len(rows)})
}

var comfyModelCategories = map[string]bool{"checkpoints": true, "clip": true, "clip_vision": true, "diffusion_models": true, "loras": true, "text_encoders": true, "vae": true, "controlnet": true, "upscale_models": true}

func comfyModelExtension(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".safetensors", ".gguf", ".ckpt", ".pt", ".pth":
		return true
	}
	return false
}

func comfyModelPath(root, path string, dir bool) bool {
	if path == "." {
		return dir
	}
	parts := strings.Split(filepath.ToSlash(path), "/")
	if root == "model_library" {
		if parts[0] != "image" && parts[0] != "video" {
			return false
		}
		parts = parts[1:]
		if len(parts) == 0 {
			return dir
		}
	}
	if !comfyModelCategories[parts[0]] {
		return false
	}
	for _, part := range parts {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return dir || len(parts) > 1 && comfyModelExtension(path)
}
