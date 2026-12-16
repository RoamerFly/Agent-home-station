// Command project-tool handles one JSON request per invocation. The local
// owner selects the input and private state directory outside the request.
package main

import (
	"context"
	"crypto/rand"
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
	"strings"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

func run(ctx context.Context, caller, input, state, session, expected string, in io.Reader, out io.Writer) error {
	return runTask(ctx, caller, input, state, session, expected, in, out, false)
}

func runTask(ctx context.Context, caller, input, state, session, expected string, in io.Reader, out io.Writer, guarded bool) error {
	switch caller {
	case "local-owner", "bilibili", "douyin", "wechat", "station":
	default:
		return tooltask.ErrDenied
	}
	if state == "" {
		return tooltask.ErrInvalid
	}
	var req tooltask.Request
	var data []byte
	var err error
	var stream *json.Decoder
	if guarded {
		stream = json.NewDecoder(in)
		var raw json.RawMessage
		err = stream.Decode(&raw)
		data = raw
	} else {
		data, err = io.ReadAll(in)
	}
	if err != nil || tooltask.Decode(data, &req) != nil || req.Caller != caller || req.Tool != projecttask.ID {
		return tooltask.ErrInvalid
	}
	if guarded && (input != "" || (req.Action != "submit" && req.Action != "cancel" && req.Action != "recover") || session == "" || expected == "") {
		return tooltask.ErrInvalid
	}
	if req.Action == "query" && req.Operation != projecttask.ProcessRead {
		if input != "" {
			return tooltask.ErrInvalid
		}
		access := projecttask.Access{State: state, Caller: caller, Session: session}
		return json.NewEncoder(out).Encode(access.QueryAt(ctx, req, expected))
	}
	if input != "" && (session != "" || expected != "") {
		return tooltask.ErrInvalid
	}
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
	if input == "" {
		access := projecttask.Access{State: state, Caller: caller, Session: session}
		if req.Action == "query" {
			return json.NewEncoder(out).Encode(access.QueryBinary(ctx, req, expected, hex.EncodeToString(hash.Sum(nil))))
		}
		if guarded {
			var challenge projecttask.CommitChallenge
			confirm := func() error {
				challenge = projecttask.CommitChallenge{TaskID: req.TaskID, Nonce: rand.Text()}
				var answer projecttask.CommitChallenge
				if json.NewEncoder(out).Encode(challenge) != nil || stream.Decode(&answer) != nil || answer != challenge {
					return tooltask.ErrDenied
				}
				return ctx.Err()
			}
			release := func() {
				challenge.Released = true
				// A disconnected host cannot answer the next fresh challenge.
				_ = json.NewEncoder(out).Encode(challenge)
			}
			r, err := access.GuardedChangeSteps(ctx, req, expected, hex.EncodeToString(hash.Sum(nil)), confirm, release)
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(r)
		}
		r, err := access.ChangeTask(ctx, req, expected, hex.EncodeToString(hash.Sum(nil)))
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(r)
	}
	file, err := localinput.Open(input)
	if err != nil {
		return tooltask.ErrDenied
	}
	defer file.Close()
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
	guarded := flag.Bool("station-commit", false, "由工作站在写入前通过标准输入输出复核授权")
	expected := flag.String("authorization-version", "", "只接受指定版本的目录授权")
	session := flag.String("session", "", "工作台当前会话 ID")
	grant := flag.String("grant", "", "登记目录 ID，或授权工作台会话使用此目录")
	revoke := flag.String("revoke", "", "撤销指定目录或对应会话的授权")
	directory := flag.String("directory", "", "主人选定的项目目录，仅用于登记")
	allow := flag.String("allow", "", "授权操作，用逗号分隔 list、read、search、mkdir、create、edit、delete、restore、recursive、permanent、rename、move、execute")
	audit := flag.String("inspect-permanent", "", "本机主人核对永久删除任务的已确认进度，传原任务编号")
	inspect := flag.String("inspect-trash", "", "本机主人核对删除任务的私有副本，传原恢复编号")
	cleanup := flag.String("cleanup-upload", "", "本机主人预览指定传输的暂存清理，调用方与会话选择原记录")
	confirm := flag.String("confirm-cleanup", "", "确认清理预览中相同版本的暂存")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch {
	case flag.NArg() != 0 || *guarded && (*inspect != "" || *audit != "" || *cleanup != "" || *confirm != "" || *grant != "" || *revoke != "" || *directory != "" || *allow != "" || *input != ""):
		err = tooltask.ErrInvalid
	case *inspect != "" || *audit != "":
		if *inspect != "" && *audit != "" || *cleanup != "" || *confirm != "" || *grant != "" || *revoke != "" || *input != "" || *expected != "" || *directory != "" || *allow != "" {
			err = tooltask.ErrInvalid
			break
		}
		access := projecttask.Access{State: *state, Caller: *caller, Session: *session}
		var info any
		if *audit != "" {
			info, err = access.InspectPermanent(ctx, *audit)
		} else {
			info, err = access.InspectTrash(ctx, *inspect)
		}
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(info)
		}
	case *cleanup != "" || *confirm != "":
		if *cleanup == "" || *grant != "" || *revoke != "" || *input != "" || *expected != "" || *directory != "" || *allow != "" {
			err = tooltask.ErrInvalid
			break
		}
		access := projecttask.Access{State: *state, Caller: *caller, Session: *session}
		var preview projecttask.CleanupPreview
		preview, err = access.CleanupUpload(ctx, *cleanup, *confirm)
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(preview)
		}
	case *grant != "" || *revoke != "":
		if *grant != "" && *revoke != "" || *input != "" || *expected != "" {
			err = tooltask.ErrInvalid
			break
		}
		id := *grant
		if *revoke != "" {
			id = *revoke
		}
		var ops []string
		if *allow != "" {
			ops = strings.Split(*allow, ",")
		}
		access := projecttask.Access{State: *state, Caller: *caller, Session: *session}
		err = access.Change(id, *directory, ops, *revoke != "")
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(map[string]any{"root_id": id, "revoked": *revoke != "", "saved": true})
		}
	case *directory != "" || *allow != "":
		err = tooltask.ErrInvalid
	default:
		err = runTask(ctx, *caller, *input, *state, *session, *expected, os.Stdin, os.Stdout, *guarded)
	}
	if err != nil {
		code := "component_unavailable"
		if errors.Is(err, tooltask.ErrInvalid) || errors.Is(err, tooltask.ErrDenied) {
			code = err.Error()
		}
		fmt.Fprintln(os.Stderr, code)
		os.Exit(1)
	}
}
