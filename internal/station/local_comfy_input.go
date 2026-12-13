package station

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/fishidentity"
	"wechat-bot/internal/workspacefs"
)

// The Station host stages a verified image into its own private ComfyUI input
// directory. The isolated WeChat script process never needs that directory.
func (h *localChatService) comfyInputUpload(w http.ResponseWriter, r *http.Request) {
	s := h.projectTools
	grant, err := h.grants.load()
	if err != nil || !grant.Media || s == nil || h.stopping.Load() {
		http.Error(w, "comfy_input_not_authorized", http.StatusForbidden)
		return
	}
	var in struct {
		Data  string `json:"data_base64"`
		SHA   string `json:"sha256"`
		Scope string `json:"wechat_scope,omitempty"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 172<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF || len(in.Data) > 171<<20 || in.Scope != "" && !validLocalRVCHex(in.Scope, 64) {
		http.Error(w, "comfy_input_invalid", http.StatusBadRequest)
		return
	}
	data, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil || len(data) == 0 || len(data) > 128<<20 {
		http.Error(w, "comfy_input_invalid", http.StatusBadRequest)
		return
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != in.SHA {
		http.Error(w, "comfy_input_digest_mismatch", http.StatusBadRequest)
		return
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		if len(data) >= 12 && string(data[4:8]) == "ftyp" {
			format = "mp4"
		}
	}
	if format != "jpeg" && format != "png" && format != "mp4" {
		http.Error(w, "comfy_input_image_invalid", http.StatusBadRequest)
		return
	}
	s.update.Lock()
	defer s.update.Unlock()
	host, err := h.home.identity.Read()
	if err != nil {
		http.Error(w, "comfy_identity_unavailable", 409)
		return
	}
	toolHost, err := s.forFish(host.FishID)
	if err != nil {
		http.Error(w, "comfy_input_not_authorized", 403)
		return
	}
	if _, err = installedLocalProject(r.Context(), toolHost, localProjectOperation{pkg: localComfyPackage, capability: localComfyCapability}); err != nil {
		http.Error(w, "comfy_input_not_authorized", 403)
		return
	}
	view, err := s.readComfyDeployment()
	if err != nil || !view.Configured {
		http.Error(w, "comfy_deployment_unavailable", http.StatusConflict)
		return
	}
	fish, _, err := fishidentity.New(stationAuthorityDir(s.home.dataDir)).Bindings()
	if err != nil || !fishidentity.ValidFishID(fish) || fish != host.FishID {
		http.Error(w, "comfy_identity_unavailable", http.StatusConflict)
		return
	}
	root := filepath.Join(stationToolPrivateDir(s.home.dataDir, "comfyui"), localComfyFishHash(fish), "input")
	h.grants.mu.Lock()
	defer h.grants.mu.Unlock()
	current, err := h.grants.readLocked()
	if err != nil || !current.equal(grant) || r.Context().Err() != nil {
		http.Error(w, "comfy_input_not_authorized", 403)
		return
	}
	name, err := stageScopedComfyInput(root, in.SHA, data, format, in.Scope)
	if err != nil {
		http.Error(w, "comfy_input_unavailable", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"filename": name, "sha256": in.SHA, "wechat_scope": in.Scope})
}

func stageComfyInput(root, sha string, data []byte, format string) (string, error) {
	return stageScopedComfyInput(root, sha, data, format, "")
}

func scopedComfyName(scope, sha, ext string) string {
	if scope == "" {
		return "wechat-" + sha + ext
	}
	return "wxref-" + localComfyDigest([]byte(scope+":"+sha)) + ext
}

func stageScopedComfyInput(root, sha string, data []byte, format, scope string) (string, error) {
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != sha || (format != "jpeg" && format != "png" && format != "mp4") {
		return "", errors.New("comfy input identity invalid")
	}
	base, err := workspacefs.EnsurePath(root)
	if err != nil {
		return "", errors.New("comfy input directory unavailable")
	}
	defer base.Close()
	ext := ".png"
	if format == "jpeg" {
		ext = ".jpg"
	} else if format == "mp4" {
		ext = ".mp4"
	}
	name := scopedComfyName(scope, sha, ext)
	if old, readErr := comfyInputDigest(base, name); readErr == nil {
		if old != sha {
			err = errors.New("image mismatch")
		}
	} else if errors.Is(readErr, os.ErrNotExist) {
		var file *os.File
		file, err = base.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, err = file.Write(data)
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				_ = base.Remove(name)
			}
		}
	} else {
		err = readErr
	}
	if err != nil {
		return "", err
	}
	return name, nil
}

func comfyInputDigest(root *os.Root, name string) (string, error) {
	f, err := openComfyRegular(root, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, (128<<20)+1))
	if err != nil || n < 1 || n > 128<<20 {
		return "", errDirectoryDenied
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// A filename alone conveys no authority. Recompute its scoped digest from
// the actual staged file, including for additional image and video inputs.
func (w localComfyWorkflow) checkComfyInputs(dataDir, fish, scope string, inputs map[string]json.RawMessage) error {
	for _, param := range w.parameters {
		raw, ok := inputs[param.ID]
		if !ok {
			continue
		}
		var name string
		if json.Unmarshal(raw, &name) != nil {
			continue
		}
		lower := strings.ToLower(name)
		reserved := strings.Contains(lower, "wxref-")
		if scope == "" {
			if reserved {
				return errDirectoryDenied
			}
			continue
		}
		media := param.Kind == "image" || param.ID == "input_video" || param.input == "file" || param.input == "video" || param.input == "image"
		if !media && !reserved && !strings.HasPrefix(lower, "wechat-") {
			continue
		}
		ext := filepath.Ext(name)
		hash, prefixed := strings.CutPrefix(strings.TrimSuffix(name, ext), "wxref-")
		if (ext != ".jpg" && ext != ".png" && ext != ".mp4") || !prefixed || !validLocalRVCHex(hash, 64) {
			return errDirectoryDenied
		}
		path := filepath.Join(stationToolPrivateDir(dataDir, "comfyui"), localComfyFishHash(fish), "input")
		root, err := workspacefs.OpenPath(path)
		if err != nil {
			return errDirectoryDenied
		}
		digest, err := comfyInputDigest(root, name)
		root.Close()
		if err != nil || name != scopedComfyName(scope, digest, ext) {
			return errDirectoryDenied
		}
	}
	return nil
}
