package station

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"wechat-bot/internal/identity"
	"wechat-bot/internal/workspacefs"
)

var localComfyTemplateMigrationMu sync.Mutex

// Personal ComfyUI graphs are templates, not completed works. Migrate the
// former directory without changing the graph bytes or registry fingerprints.
// The old tree remains available to the previous binary after a rollback.
func localComfyPersonalTemplateRoot(ctx context.Context, home string) (string, error) {
	localComfyTemplateMigrationMu.Lock()
	defer localComfyTemplateMigrationMu.Unlock()
	legacy := filepath.Join(home, "workflows", "comfyui")
	parentPath := filepath.Join(home, "templates")
	target := filepath.Join(parentPath, "comfyui")
	parent, err := workspacefs.EnsurePath(parentPath)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	oldInfo, oldErr := os.Lstat(legacy)
	if oldErr != nil && !os.IsNotExist(oldErr) {
		return "", oldErr
	}
	oldExists := oldErr == nil
	if oldExists && (!oldInfo.IsDir() || oldInfo.Mode()&os.ModeSymlink != 0) {
		return "", errors.New("旧 ComfyUI 工作流目录不是普通目录")
	}
	if info, err := parent.Lstat("comfyui"); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("个人模板目录与已有文件冲突")
		}
		root, err := workspacefs.OpenExistingDirectory(parent, "comfyui")
		if err != nil {
			return "", err
		}
		_, registryErr := root.Stat(localComfyWorkflowRegistryFile)
		root.Close()
		if oldExists && os.IsNotExist(registryErr) {
			return "", errors.New("个人模板目录已有内容，未覆盖旧工作流")
		}
		if registryErr != nil && !os.IsNotExist(registryErr) {
			return "", registryErr
		}
		return target, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if !oldExists {
		return target, nil
	}
	source, err := workspacefs.OpenPath(legacy)
	if err != nil {
		return "", err
	}
	defer source.Close()
	stageName := ".comfyui-migrate-" + identity.RandomToken()
	if err := parent.Mkdir(stageName, 0700); err != nil {
		return "", err
	}
	stagePath := filepath.Join(parentPath, stageName)
	defer parent.RemoveAll(stageName) // Pinned parent; only this newly created staging tree.
	stage, err := workspacefs.OpenExistingDirectory(parent, stageName)
	if err != nil {
		return "", err
	}
	if err := copyPersonalComfyTree(ctx, source, stage); err != nil {
		stage.Close()
		return "", err
	}
	stage.Close()
	if _, err := loadLocalComfyWorkflows(stagePath); err != nil {
		return "", err
	}
	if _, err := parent.Lstat("comfyui"); !os.IsNotExist(err) {
		if err == nil {
			return "", errors.New("个人模板目录已由其他进程创建，未覆盖")
		}
		return "", err
	}
	if err := parent.Rename(stageName, "comfyui"); err != nil {
		return "", err
	}
	return target, nil
}

func copyPersonalComfyTree(ctx context.Context, source, target *os.Root) error {
	dir, err := workspacefs.OpenDirectory(source, ".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		info, err := source.Lstat(name)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("个人工作流包含不可迁移的链接或文件")
		}
		if info.IsDir() {
			if err := target.Mkdir(name, 0700); err != nil {
				return err
			}
			from, err := workspacefs.OpenExistingDirectory(source, name)
			if err != nil {
				return err
			}
			to, err := workspacefs.OpenExistingDirectory(target, name)
			if err != nil {
				from.Close()
				return err
			}
			err = copyPersonalComfyTree(ctx, from, to)
			from.Close()
			to.Close()
			if err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return errors.New("个人工作流包含不可迁移的特殊文件")
		}
		if err := copyPersonalComfyFile(ctx, source, target, name, info.Size()); err != nil {
			return err
		}
	}
	return nil
}

func copyPersonalComfyFile(ctx context.Context, source, target *os.Root, name string, size int64) error {
	in, err := workspacefs.OpenRegular(source, name)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := target.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, copyErr := io.CopyBuffer(comfyMigrationWriter{ctx: ctx, out: io.MultiWriter(out, hash)}, in, make([]byte, 1<<20))
	if copyErr == nil {
		copyErr = out.Sync()
	}
	copyErr = errors.Join(copyErr, out.Close())
	if copyErr != nil || n != size {
		return errors.New("个人工作流复制中断")
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return err
	}
	verifiedSource := sha256.New()
	if n, err := io.Copy(verifiedSource, in); err != nil || n != size || !bytes.Equal(hash.Sum(nil), verifiedSource.Sum(nil)) {
		return errors.New("迁移时个人工作流源文件发生变化")
	}
	verified, err := workspacefs.OpenRegular(target, name)
	if err != nil {
		return err
	}
	defer verified.Close()
	verifiedTarget := sha256.New()
	if n, err := io.Copy(verifiedTarget, verified); err != nil || n != size || !bytes.Equal(hash.Sum(nil), verifiedTarget.Sum(nil)) {
		return errors.New("个人工作流副本校验失败")
	}
	return nil
}

type comfyMigrationWriter struct {
	ctx context.Context
	out io.Writer
}

func (w comfyMigrationWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.out.Write(p)
}
