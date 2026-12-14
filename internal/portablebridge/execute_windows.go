package portablebridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/workspacefs"
)

// Copy only indexed files into a fresh directory. Extra modules or DLLs in
// the installation cannot be loaded alongside the approved runtime.
func stageTool(ctx context.Context, p Package, dir, python string) error {
	root, err := workspacefs.OpenPath(p.Directory)
	if err != nil {
		return ErrAccess
	}
	defer root.Close()
	files := maps.Clone(p.Files)
	if !p.native {
		py, index := Runtime(p.Directory)
		if py == "" || py != python {
			return ErrAccess
		}
		files[pythonIndex] = py
		for n, hash := range index {
			if !fs.ValidPath(n) || strings.ContainsAny(n, "\\:") {
				return ErrAccess
			}
			files["runtime/python/"+n] = hash
		}
	}
	for name, digest := range files {
		if ctx.Err() != nil || !filepath.IsLocal(name) {
			return ErrAccess
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		if os.MkdirAll(filepath.Dir(path), 0700) != nil {
			return ErrAccess
		}
		src, e := workspacefs.OpenRegular(root, filepath.FromSlash(name))
		if e != nil {
			return ErrAccess
		}
		dst, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			src.Close()
			return ErrAccess
		}
		h := sha256.New()
		_, e = io.Copy(io.MultiWriter(dst, h), src)
		src.Close()
		if closeErr := dst.Close(); e != nil || closeErr != nil || fmt.Sprintf("%x", h.Sum(nil)) != digest {
			return ErrAccess
		}
	}
	return nil
}

// Execute keeps the authorized input and staged copy pinned through finish.
// Only the adapter builds arguments and selects output paths.
type Input struct {
	Access                projecttask.Access
	Version, Root, Python string
	Path, Resource        string
	MaxBytes              int64
	Validate, Watch       func(context.Context) error
}

func (p Package) Execute(ctx context.Context, in Input, arguments func(input, output string) ([]string, error), finish func(stdout []byte, runErr error, digest, revision, output string) (string, error)) (string, error) {
	ext := strings.ToLower(filepath.Ext(in.Path))
	tmp, err := os.MkdirTemp("", "project-tool-")
	if err != nil {
		return "", ErrAccess
	}
	defer os.RemoveAll(tmp)
	input := filepath.Join(tmp, "input"+ext)
	output := tmp
	args, err := arguments(input, output)
	if err != nil {
		return "", err
	}
	f, revision, err := in.Access.OpenRead(ctx, in.Version, in.Root, in.Path, in.Resource)
	if err != nil {
		return "", ErrAccess
	}
	defer f.Close()
	if f.Size > in.MaxBytes {
		return "", fmt.Errorf("该工具单文件上限为 %d MiB，请拆分后处理", in.MaxBytes>>20)
	}
	out, err := os.OpenFile(input, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return "", ErrAccess
	}
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(out, h), f)
	if closeErr := out.Close(); err != nil || closeErr != nil || size != f.Size {
		return "", ErrAccess
	}
	pinned, err := localinput.Open(input)
	if err != nil {
		return "", ErrAccess
	}
	defer pinned.Close()
	digest := fmt.Sprintf("%x", h.Sum(nil))
	stdout, runErr, err := p.run(ctx, tmp, in.Python, args, in.Validate, in.Watch)
	if err != nil {
		return "", err
	}
	return finish(stdout, runErr, digest, revision, output)
}

// Generate stages a native text-to-file tool without requesting access to
// project inputs. Only the caller can commit the temporary result.
func (p Package) Generate(ctx context.Context, args []string, validate, watch func(context.Context) error, finish func([]byte, string) (string, error)) (string, error) {
	if !p.native || validate == nil || watch == nil || finish == nil {
		return "", ErrAccess
	}
	tmp, e := os.MkdirTemp("", "speech-tool-")
	if e != nil {
		return "", ErrAccess
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "speech.wav")
	data, runErr, e := p.run(ctx, tmp, "", append(args, "--output", path), validate, watch)
	if e != nil {
		return "", e
	}
	if runErr != nil {
		return "", errors.New("合成失败，请核对语音模型、声线、语言和后端。长文本请分段生成不同文件")
	}
	return finish(data, path)
}

// ExecutePublic uses the same pinned runtime without opening a project.
// The public reader receives only its validated command arguments.
func (p Package) ExecutePublic(ctx context.Context, python string, args []string, validate, watch func(context.Context) error) ([]byte, error, error) {
	tmp, err := os.MkdirTemp("", "public-reader-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(tmp)
	return p.run(ctx, tmp, python, args, validate, watch)
}

// ExecuteNative runs a verified CLI beside caller-owned temporary input and
// receipt files. Callers must use a fresh private directory and remove it.
func (p Package) ExecuteNative(ctx context.Context, tmp string, args []string, validate, watch func(context.Context) error) ([]byte, error, error) {
	if !p.native || validate == nil || watch == nil {
		return nil, nil, ErrAccess
	}
	return p.run(ctx, tmp, "", args, validate, watch)
}

func (p Package) run(ctx context.Context, tmp, python string, args []string, validate, watch func(context.Context) error) ([]byte, error, error) {
	dir := filepath.Join(tmp, "tool")
	if err := stageTool(ctx, p, dir, python); err != nil {
		return nil, nil, err
	}
	if err := validate(ctx); err != nil {
		return nil, nil, err
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTicker(500 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-run.Done():
				return
			case <-timer.C:
				if e := watch(run); e != nil {
					cancel()
					return
				}
			}
		}
	}()
	cmd := exec.CommandContext(run, filepath.Join(dir, "Tool.exe"), args...)
	cmd.Dir = dir
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + filepath.Join(os.Getenv("SystemRoot"), "System32"), "TEMP=" + tmp, "TMP=" + tmp}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	err := runProcess(cmd)
	stopped := run.Err() != nil
	cancel()
	<-done
	if stopped || validate(ctx) != nil {
		return nil, nil, ErrAccess
	}
	return stdout.Bytes(), err, nil
}
