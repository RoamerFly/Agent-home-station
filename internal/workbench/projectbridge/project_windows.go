package projectbridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"wechat-bot/internal/localinput"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

// Owner-selected options are deliberately outside the untrusted task envelope.
// Discovery does not approve an executable or select an input on the user's behalf.
type Options struct {
	Input, State, Approved, Session string
	Authorization                   string
	BeforeCommit                    func(context.Context) error
}

func runProject(ctx context.Context, name string, raw []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = filepath.Dir(name)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH="}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = bytes.NewReader(raw)
	return cmd.Output()
}

func (o Options) Invoke(ctx context.Context, id, directory string, catalog pluginhost.ToolCatalog, in io.Reader, out io.Writer) error {
	if o.State == "" || len(o.Approved) != 64 {
		return tooltask.ErrDenied
	}
	tool, paused := catalog.ProjectForTask()
	digestDeclared := slices.ContainsFunc(tool.Capabilities, func(c pluginhost.CatalogCapability) bool {
		return c.ID == "project.digest" && c.Discoverable && c.Implementation == "ready"
	})
	if tool.Status != "ready" || tool.Standalone == nil || tool.Standalone.Mode != "cli" ||
		tool.Standalone.Protocol != tooltask.Protocol || !pluginhost.DependencyCompatible("^0.1.0", tool.Version) ||
		!digestDeclared || !slices.Contains(tool.Permissions, "workspace.read") {
		return errors.New("未发现兼容的独立项目开发工具")
	}
	raw, err := io.ReadAll(in)
	var req tooltask.Request
	if err != nil || tooltask.Decode(raw, &req) != nil || req.Protocol != tooltask.Protocol ||
		req.Tool != tool.ID || req.Caller != id || req.Action == "submit" && o.Input != "" && req.Operation != "project.digest" {
		return tooltask.ErrInvalid
	}
	if paused && req.Action != "status" && req.Action != "cancel" {
		return errors.New("项目开发工具已停用，只能查询或取消原任务")
	}
	folder := tool.ProgramDirectory(directory)
	if folder == "" {
		return tooltask.ErrDenied
	}
	name, err := filepath.Abs(filepath.Join(folder, filepath.FromSlash(tool.Standalone.Entrypoint)))
	if err != nil {
		return tooltask.ErrDenied
	}
	program, err := localinput.Open(name)
	if err != nil {
		return tooltask.ErrDenied
	}
	defer program.Close()
	h := sha256.New()
	if _, err = io.Copy(h, program); err != nil || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), o.Approved) {
		return errors.New("工具程序与主人批准的 SHA-256 不符")
	}
	if o.Input == "" {
		query := req.Action == "query"
		ops := []string{"server_status", "server_list", "server_read", "server_search", "server_delete_preview", "server_copy_preview"}
		if req.Operation == projecttask.ProcessRun || req.Operation == projecttask.ProcessRead {
			if !slices.Contains(tool.Permissions, "process.execute") || !(query && req.Operation == projecttask.ProcessRead || req.Action == "submit" && req.Operation == projecttask.ProcessRun) {
				return tooltask.ErrDenied
			}
			ops = []string{req.Operation}
		} else if !query {
			if !slices.Contains(tool.Permissions, "workspace.write") || !slices.Contains([]string{"submit", "status", "cancel", "recover"}, req.Action) {
				return tooltask.ErrDenied
			}
			ops = []string{"server_mkdir", "server_write", "server_edit", "server_delete", "server_restore", "server_copy", "server_rename", "server_move"}
		}
		if o.Session == "" || (query || req.Action == "submit") && (!slices.Contains(ops, req.Operation) ||
			!slices.ContainsFunc(tool.Capabilities, func(c pluginhost.CatalogCapability) bool {
				return c.ID == req.Operation && c.Discoverable && c.Implementation == "ready"
			})) {
			return tooltask.ErrDenied
		}
		state, err := filepath.Abs(o.State)
		if err != nil {
			return tooltask.ErrDenied
		}
		access := projecttask.Access{Caller: id, Session: o.Session, State: state}
		// The application revalidates the query independently of the child.
		// Only the application-verified result may leave this boundary.
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		probe := req
		probe.Action = "query"
		probe.Operation, probe.Resources, probe.Parameters = "server_status", nil, json.RawMessage(`{}`)
		expected := access.Query(ctx, probe)
		if expected.State == "rejected" {
			expected.Operation = req.Operation
			return json.NewEncoder(out).Encode(expected)
		}
		if o.Authorization != "" && o.Authorization != expected.Authorization {
			return tooltask.ErrChanged
		}
		args := []string{"--caller", id, "--state", state, "--session", o.Session, "--authorization-version", expected.Authorization}
		var data []byte
		if !query && o.BeforeCommit != nil {
			data, err = guarded(ctx, name, req, raw, o.BeforeCommit, args...)
		} else {
			data, err = runProject(ctx, name, raw, args...)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return tooltask.ErrDenied
		}
		if !query {
			var receipt tooltask.Receipt
			if tooltask.Decode(data, &receipt) != nil {
				return tooltask.ErrChanged
			}
			verified, err := access.VerifyChange(ctx, req, expected.Authorization, strings.ToLower(o.Approved), receipt)
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(verified)
		}
		verified := access.QueryBinary(ctx, req, expected.Authorization, strings.ToLower(o.Approved))
		encoded, err := json.Marshal(verified)
		if err != nil || !bytes.Equal(bytes.TrimSpace(data), encoded) {
			return tooltask.ErrChanged
		}
		return json.NewEncoder(out).Encode(verified)
	}
	if o.Session != "" || req.Action == "query" {
		return tooltask.ErrInvalid
	}
	input, err := localinput.Open(o.Input)
	if err != nil {
		return tooltask.ErrDenied
	}
	defer input.Close()
	state, err := filepath.Abs(o.State)
	if err != nil {
		return tooltask.ErrDenied
	}
	data, err := runProject(ctx, name, raw, "--caller", id, "--input", input.Name(), "--state", state)
	var r tooltask.Receipt
	if err != nil || tooltask.Decode(data, &r) != nil || r.Protocol != tooltask.Protocol ||
		r.TaskID != req.TaskID || r.Caller != id || r.Tool != req.Tool {
		return errors.New("回执无法核对，请查询原任务")
	}
	if r.State == "completed" || r.State == "partial" {
		if projecttask.VerifyDigest(input, req, r) != nil {
			return errors.New("处理范围、续办位置或摘要无法核实")
		}
	}
	return json.NewEncoder(out).Encode(r)
}
