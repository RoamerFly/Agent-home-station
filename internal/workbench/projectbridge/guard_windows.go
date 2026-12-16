package projectbridge

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
)

// Only ordinary single-root changes are available to desktop chat. No
// process execution, permanent deletion or multi-step release protocol.
func guarded(ctx context.Context, name string, req tooltask.Request, raw []byte, check func(context.Context) error, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, append(args, "--station-commit")...)
	cmd.Dir = filepath.Dir(name)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH="}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	finished := false
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	if _, err = in.Write(append(raw, '\n')); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(out)
	for {
		line, e := reader.ReadBytes('\n')
		if e != nil {
			return nil, e
		}
		var challenge projecttask.CommitChallenge
		if tooltask.Decode(line, &challenge) == nil && challenge.Nonce != "" && challenge.TaskID == req.TaskID && !challenge.Released {
			if err = check(ctx); err != nil || ctx.Err() != nil {
				_ = in.Close()
				_, _ = io.Copy(io.Discard, reader)
				_ = cmd.Wait()
				finished = true
				return nil, tooltask.ErrDenied
			}
			if err = json.NewEncoder(in).Encode(challenge); err != nil {
				return nil, err
			}
			continue
		}
		_ = in.Close()
		if _, e = reader.ReadByte(); e != io.EOF {
			return nil, tooltask.ErrChanged
		}
		err = cmd.Wait()
		finished = true
		return line, err
	}
}
