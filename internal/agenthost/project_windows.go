package agenthost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// RunProjectArgv is the synchronous offline broker path. Its caller provides
// a fresh project copy and a private spool. Output stays in the spool for
// verified, paged reads rather than being truncated in a chat buffer.
func RunProjectArgv(ctx context.Context, runner WindowsConfig, runtimeDir, work, id string, argv []string) (int, error) {
	bad := errors.New("invalid_project_runner")
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) || !filepath.IsAbs(runtimeDir) || runner.MusicRegistration != "" || runner.Shell != "" || !filepath.IsLocal(id) || filepath.Base(id) != id {
		return 0, bad
	}
	cfg := Defaults()
	cfg.Mode = "full"
	runner.EphemeralProject = true
	cfg.Windows = &runner
	cfg.Isolation = &Isolation{ReadOnly: []string{runtimeDir}}
	cfg.Roots = []string{work}
	if cfg.Validate() != nil || executableUnderGrantedRoot(cfg, argv[0]) != nil {
		return 0, bad
	}
	for _, s := range argv {
		if strings.ContainsRune(s, 0) {
			return 0, bad
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	err := runWindowsRequest(ctx, cfg, id, work, "", argv, io.Discard)
	var nonzero *windowsExitError
	if err != nil && !errors.As(err, &nonzero) {
		return 0, err
	}
	var r struct {
		Exit      *int   `json:"exit_code"`
		Error     string `json:"error"`
		TimedOut  bool   `json:"timed_out"`
		Cancelled bool   `json:"cancelled"`
	}
	data, err := os.ReadFile(filepath.Join(runner.Spool, id, "result.json"))
	if err != nil || json.Unmarshal(data, &r) != nil {
		return 0, bad
	}
	if r.TimedOut {
		return 0, context.DeadlineExceeded
	}
	if r.Cancelled {
		return 0, context.Canceled
	}
	if r.Error != "" || r.Exit == nil {
		return 0, bad
	}
	return *r.Exit, nil
}
