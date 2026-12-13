package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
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
type projectOptions struct {
	input, state, approved string
}

func (o projectOptions) invoke(id, directory string, catalog pluginhost.ToolCatalog, in io.Reader, out io.Writer) error {
	if o.input == "" || o.state == "" || len(o.approved) != 64 {
		return tooltask.ErrDenied
	}
	var tool pluginhost.CatalogTool
	for _, t := range catalog.Tools {
		if t.ID == "project-development" {
			tool = t
			break
		}
	}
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
		req.Tool != tool.ID || req.Caller != id || req.Action == "submit" && req.Operation != "project.digest" {
		return tooltask.ErrInvalid
	}
	name, err := filepath.Abs(filepath.Join(directory, tool.Directory, filepath.FromSlash(tool.Standalone.Entrypoint)))
	if err != nil {
		return tooltask.ErrDenied
	}
	program, err := localinput.Open(name)
	if err != nil {
		return tooltask.ErrDenied
	}
	defer program.Close()
	h := sha256.New()
	if _, err = io.Copy(h, program); err != nil || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), o.approved) {
		return errors.New("工具程序与主人批准的 SHA-256 不符")
	}
	input, err := localinput.Open(o.input)
	if err != nil {
		return tooltask.ErrDenied
	}
	defer input.Close()
	state, err := filepath.Abs(o.state)
	if err != nil {
		return tooltask.ErrDenied
	}
	cmd := exec.Command(name, "--caller", id, "--input", input.Name(), "--state", state)
	cmd.Dir = filepath.Dir(name)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH="}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = bytes.NewReader(raw)
	data, err := cmd.Output()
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
