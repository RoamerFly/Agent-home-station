package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"wechat-bot/internal/packagecheckout"
	"wechat-bot/internal/workspacefs"
)

var errComfyNodes = errors.New("station_comfyui_custom_nodes_invalid")

// Only the owner sees this review. A node's imports and data can change its
// behavior, so the approval covers the entire tree, including empty directories.
type comfyNodesReview struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
}

func comfyNodesPath(data string) string {
	return filepath.Join(data, "resources", "comfyui", "custom_nodes")
}

// WalkDir sorts by name. When staging, hash exactly the bytes copied, then
// independently reopen the published tree before passing it to Python.
func reviewComfyNodes(ctx context.Context, path string, dst *os.Root) (*comfyNodesReview, error) {
	root, err := workspacefs.OpenPath(path)
	if err != nil {
		return nil, errComfyNodes
	}
	defer root.Close()
	summary := &comfyNodesReview{Path: path}
	h := sha256.New()
	err = fs.WalkDir(workspacefs.FS(root), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		rel := filepath.FromSlash(name)
		info, err := root.Lstat(rel)
		if err != nil || info.IsDir() != d.IsDir() || (!info.IsDir() && !info.Mode().IsRegular()) {
			return errComfyNodes
		}
		if info.IsDir() {
			fmt.Fprintf(h, "dir %q\n", name)
			if dst != nil {
				return dst.Mkdir(rel, 0700)
			}
			return nil
		}
		src, err := workspacefs.OpenRegular(root, rel)
		if err != nil {
			return err
		}
		defer src.Close()
		sum := sha256.New()
		var writer io.Writer = sum
		var out *os.File
		if dst != nil {
			out, err = dst.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			writer = io.MultiWriter(out, sum)
		}
		n, err := io.Copy(writer, comfyNodeReader{ctx, src})
		if out != nil {
			err = errors.Join(err, out.Close())
		}
		if err != nil || n != info.Size() {
			return errComfyNodes
		}
		fmt.Fprintf(h, "file %q %x\n", name, sum.Sum(nil))
		summary.Files++
		summary.Bytes += n
		return nil
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errComfyNodes
	}
	summary.SHA256 = hex.EncodeToString(h.Sum(nil))
	return summary, nil
}

type comfyNodeReader struct {
	ctx context.Context
	src io.Reader
}

func (r comfyNodeReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(b)
}

func checkComfyNodes(ctx context.Context, path, pin string) error {
	if path == "" && pin == "" {
		return nil
	}
	if path == "" || len(pin) != sha256.Size*2 {
		return errComfyNodes
	}
	summary, err := reviewComfyNodes(ctx, path, nil)
	if err != nil {
		return err
	}
	if summary.SHA256 != pin {
		return errComfyNodes
	}
	return nil
}

func comfyNodeSnapshot(private, pin string) string {
	return filepath.Join(private, "node-versions", pin, "custom_nodes")
}

func stageComfyNodes(ctx context.Context, private string, r localComfyRegistration) (string, error) {
	if r.CustomNodes == "" && r.CustomNodesSHA256 == "" {
		return "", nil
	}
	pin := r.CustomNodesSHA256
	if _, err := hex.DecodeString(pin); err != nil || len(pin) != sha256.Size*2 {
		return "", errComfyNodes
	}
	versions, err := workspacefs.EnsurePath(filepath.Join(private, "node-versions"))
	if err != nil {
		return "", errComfyNodes
	}
	defer versions.Close()
	target := comfyNodeSnapshot(private, pin)
	if _, err = versions.Lstat(pin); errors.Is(err, os.ErrNotExist) {
		name, stage, err := packagecheckout.NewStage(versions)
		if err != nil {
			return "", errComfyNodes
		}
		defer versions.RemoveAll(name)
		dst, err := workspacefs.EnsureDirectory(stage, "custom_nodes")
		stage.Close()
		if err != nil {
			return "", errComfyNodes
		}
		summary, err := reviewComfyNodes(ctx, r.CustomNodes, dst)
		dst.Close()
		if err != nil {
			return "", err
		}
		if summary.SHA256 != pin {
			return "", errComfyNodes
		}
		// A racing start may have published the same version. Never replace it.
		if err = versions.Rename(name, pin); err != nil {
			if _, err = versions.Lstat(pin); err != nil {
				return "", errComfyNodes
			}
		}
	} else if err != nil {
		return "", errComfyNodes
	}
	if err := checkComfyNodes(ctx, target, pin); err != nil {
		return "", err
	}
	return target, nil
}
