// Command project-tool handles one JSON request per invocation. The local
// owner selects the input and private state directory outside the request.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

func run(ctx context.Context, caller, input, state string, in io.Reader, out io.Writer) error {
	switch caller {
	case "local-owner", "bilibili", "douyin", "wechat", "station":
	default:
		return tooltask.ErrDenied
	}
	if input == "" || state == "" {
		return tooltask.ErrInvalid
	}
	var req tooltask.Request
	data, err := io.ReadAll(in)
	if err != nil || tooltask.Decode(data, &req) != nil || req.Caller != caller || req.Tool != projecttask.ID {
		return tooltask.ErrInvalid
	}
	file, err := localinput.Open(input)
	if err != nil {
		return tooltask.ErrDenied
	}
	defer file.Close()
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err := localinput.Open(binary)
	if err != nil {
		return err
	}
	defer exe.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, exe); err != nil {
		return err
	}
	root, err := filepath.Abs(state)
	if err != nil {
		return err
	}
	ledger := filepath.Join(root, "component-tasks", projecttask.ID)
	dir, err := workspacefs.EnsurePath(ledger)
	if err != nil {
		return err
	}
	defer dir.Close()
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		st, err := dir.Lstat("plugins.sqlite" + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return tooltask.ErrDenied
		}
	}
	store, err := pluginhost.OpenStore(ledger, "local-owner")
	if err != nil {
		return err
	}
	defer store.Close()
	service := tooltask.Service{
		Caller: caller, Tool: projecttask.ID, Version: "1", ConfigRevision: "1",
		Digest: hex.EncodeToString(hash.Sum(nil)), Store: store,
		Resolve: func(req tooltask.Request) (tooltask.Plan, error) {
			return projecttask.ResolveDigest(file, func() bool {
				st, err := file.Stat()
				return err == nil && st.Size() == file.Size
			}, req)
		},
	}
	return json.NewEncoder(out).Encode(service.Run(ctx, req))
}

func main() {
	input := flag.String("input", "", "本机主人本次选定的只读文件")
	state := flag.String("state", "", "本机主人指定的私有任务数据目录")
	caller := flag.String("caller", "local-owner", "本机调用来源，用于隔离回执，不授予额外权限")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *caller, *input, *state, os.Stdin, os.Stdout); err != nil {
		code := "component_unavailable"
		if errors.Is(err, tooltask.ErrInvalid) || errors.Is(err, tooltask.ErrDenied) {
			code = err.Error()
		}
		fmt.Fprintln(os.Stderr, code)
		os.Exit(1)
	}
}
