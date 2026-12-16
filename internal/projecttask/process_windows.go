package projecttask

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

const (
	ProcessRun  = "server_windows_process"
	ProcessRead = "server_process_read"
)

// The component builder overlays this marker with a fresh archive of the
// pinned interpreter and our broker sources. Source-only builds fail closed.
//
//go:embed runner.payload
var projectRunner []byte

type processInput struct {
	Source    string   `json:"source"`
	Directory treeSpec `json:"directory"`
	Version   string   `json:"resource_version"`
	Expected  string   `json:"expected_sha256"`
	Program   string   `json:"program"`
	Seconds   int64    `json:"timeout_seconds"`
}
type processSpec struct {
	processInput
	Arguments string `json:"args_sha256"`
}

func normalizeProcess(req tooltask.Request) (tooltask.Request, []byte, error) {
	var in struct {
		processInput
		Args    []string        `json:"args"`
		Timeout json.RawMessage `json:"timeout_seconds"`
	}
	if tooltask.Decode(req.Parameters, &in) != nil {
		return req, nil, tooltask.ErrInvalid
	}
	if in.Timeout == nil {
		in.Seconds = 60
	} else if json.Unmarshal(in.Timeout, &in.Seconds) != nil {
		return req, nil, tooltask.ErrInvalid
	}
	if !validChangePath(in.Source) || !in.Directory.Recursive || in.Directory.Entries < 2 || !validChangePath(in.Program) || in.Seconds < 1 || in.Seconds > int64((1<<63-1)/time.Second) {
		return req, nil, tooltask.ErrInvalid
	}
	switch strings.ToLower(filepath.Ext(in.Program)) {
	case ".py", ".exe":
	default:
		return req, nil, tooltask.ErrInvalid
	}
	for _, h := range []string{in.Expected, in.Version} {
		if b, err := hex.DecodeString(h); err != nil || len(b) != 32 {
			return req, nil, tooltask.ErrInvalid
		}
	}
	for _, s := range in.Args {
		if strings.ContainsRune(s, 0) {
			return req, nil, tooltask.ErrInvalid
		}
	}
	args, _ := json.Marshal(in.Args)
	req.Parameters, _ = json.Marshal(processSpec{in.processInput, sumJSON(in.Args)})
	return req, args, nil
}

func stationProcessKey(req tooltask.Request, p processSpec) string {
	return sumJSON([]any{req.Operation, req.Resources, p})
}

func processSpool(w workspace, binary, id string) (string, string) {
	base := filepath.Join(w.state, "component-tasks", ID, "process")
	// A station session already owns a private per-approval state root.
	// Avoid repeating its tool and session hierarchy in the broker path.
	if slices.Contains(w.roots["projects"].Allow, "station_execute") {
		base = filepath.Join(w.state, "runs")
	}
	return base, sumJSON([]string{w.scope, binary, id})
}

func (a Access) resolveProcess(w workspace, req tooltask.Request, data []byte, binary string, store *pluginhost.Store) (tooltask.Plan, error) {
	var p processSpec
	var plan tooltask.Plan
	if len(req.Resources) != 1 || tooltask.Decode(req.Parameters, &p) != nil {
		return plan, tooltask.ErrInvalid
	}
	root := w.roots[req.Resources[0]]
	// Only an approved host pipe can launch from a station registry.
	// Status and output validation reconstruct the plan without running it.
	station := req.Caller == "station" && req.Resources[0] == "projects" && slices.Contains(root.Allow, "station_execute")
	allowed := slices.Contains(root.Allow, "execute")
	if w.confirmPublication != nil {
		allowed = station
	} else if w.receiptOnly && station {
		allowed = true
	}
	if !root.canReadTree(true) || !allowed {
		return plan, tooltask.ErrDenied
	}
	plan.Authorization = w.scope
	plan.Effective = req.Parameters
	plan.Check = func() bool {
		id, e := rootIdentity(root.Path)
		return e == nil && id == root.Identity && a.checkRevision(context.Background(), w.revision) == nil
	}
	plan.Execute = func(ctx context.Context, save func(tooltask.Progress) error) tooltask.Outcome {
		out := tooltask.Outcome{Progress: tooltask.Progress{Unit: "steps", Total: 3}}
		var args []string
		if w.receiptOnly || json.Unmarshal(data, &args) != nil || sumJSON(args) != p.Arguments {
			out.ErrorCode = "invalid_request"
			return out
		}
		check := func() error {
			if e := ctx.Err(); e != nil {
				return e
			}
			if !plan.Check() {
				return tooltask.ErrDenied
			}
			job, e := store.ComponentJob(ctx, ID, a.Caller, req.TaskID)
			if e != nil || job.State != "submitting" {
				return tooltask.ErrChanged
			}
			if job.CancelRequested {
				return tooltask.ErrCancelled
			}
			return nil
		}
		step := func() error {
			out.Progress.Processed++
			return save(out.Progress)
		}
		e := save(out.Progress)
		if e == nil {
			e = runProject(ctx, w, req, binary, root, p, args, &out, check, step)
		}
		switch {
		case e == nil:
			out.Progress.Processed = out.Progress.Total
			if out.Process.ExitCode != 0 {
				out.ErrorCode = "process_exit"
			}
		case errors.Is(e, tooltask.ErrCancelled), errors.Is(e, context.Canceled):
			out.ErrorCode = "cancelled"
		case errors.Is(e, context.DeadlineExceeded):
			out.ErrorCode = "process_timeout"
		case errors.Is(e, tooltask.ErrChanged):
			out.ErrorCode = "resource_changed"
		case errors.Is(e, tooltask.ErrDenied), errors.Is(e, errTreeBlocked):
			out.ErrorCode = "access_denied"
		case errors.Is(e, errNoRunner):
			out.ErrorCode = "runner_unavailable"
		default:
			out.ErrorCode = "process_unverified"
		}
		return out
	}
	return plan, nil
}

var errNoRunner = errors.New("runner_unavailable")

func extractRunner(dir string) error {
	r, e := zip.NewReader(bytes.NewReader(projectRunner), int64(len(projectRunner)))
	if e != nil {
		return errNoRunner
	}
	if e = os.Mkdir(filepath.Join(dir, "python"), 0700); e != nil {
		return e
	}
	for _, file := range r.File {
		if !file.Mode().IsRegular() || !filepath.IsLocal(file.Name) {
			return errNoRunner
		}
		src, e := file.Open()
		if e != nil {
			return e
		}
		b, e := io.ReadAll(src)
		src.Close()
		if e != nil || os.WriteFile(filepath.Join(dir, file.Name), b, 0600) != nil {
			return errNoRunner
		}
	}
	return nil
}

// Only the copied, checked project becomes writable. No grant gives a
// child direct access to a registered root, the ledger, or another job.
func stageProgram(w workspace, req tooltask.Request, g selectedRoot, p processSpec, dir string, check func() error) error {
	src, e := g.projectTree(p.Source)
	if e != nil {
		return e
	}
	defer src.parent.Close()
	tick := func(int) error { return check() }
	t, v, e := src.copySource(w, req.Resources[0], p.Source, true, tick)
	if e != nil {
		return e
	}
	if v != p.Version || len(t.items) != p.Directory.Entries || t.copyArtifact().SHA256 != p.Expected {
		return tooltask.ErrChanged
	}
	if !slices.ContainsFunc(t.items, func(i tooltask.ManifestEntry) bool { return i.Path == p.Program && !i.Directory }) {
		return tooltask.ErrDenied
	}
	f, e := src.open(false)
	if e != nil {
		return e
	}
	defer f.Close()
	base, e := workspacefs.OpenPath(dir)
	if e != nil {
		return e
	}
	defer base.Close()
	parent, e := workspacefs.OpenDirectory(base, ".")
	if e != nil {
		return e
	}
	defer parent.Close()
	st := stagedTree{root: treeSlot{parent: parent, full: filepath.Join(dir, "work")}}
	st.handle, e = st.root.createCopyEntry(true)
	if e != nil {
		return e
	}
	defer st.handle.Close()
	if e = st.fill(src, f, t.items, nil, 0, tick); e != nil {
		return e
	}
	verified, e := scanTarget(st.handle, st.root.full, true, true, tick)
	if e != nil || verified.copyArtifact() != t.copyArtifact() || !slices.Equal(verified.items, st.created) {
		return tooltask.ErrChanged
	}
	return check()
}

func runProject(ctx context.Context, w workspace, req tooltask.Request, binary string, g selectedRoot, p processSpec, args []string, out *tooltask.Outcome, check, step func() error) (runErr error) {
	spool, id := processSpool(w, binary, req.TaskID)
	base, e := workspacefs.EnsurePath(spool)
	if e != nil {
		return e
	}
	defer base.Close()
	station := slices.Contains(w.roots["projects"].Allow, "station_execute")
	if station {
		release, err := hostfile.TryLock(filepath.Join(spool, id+".lock"))
		if err != nil {
			return tooltask.ErrChanged
		}
		defer release()
		if _, err = base.Lstat(id + ".copy"); !errors.Is(err, os.ErrNotExist) {
			return tooltask.ErrChanged
		}
	}
	dir, e := os.MkdirTemp(spool, "work-")
	if e != nil {
		return e
	}
	marker := runCopy{ID: id, Name: filepath.Base(dir)}
	marker.Identity, e = rootIdentity(dir)
	if e != nil {
		out.CleanupPending = true
		return e
	}
	defer func() {
		if station && errors.Is(runErr, tooltask.ErrDenied) {
			marker.Denied = true
			if marker.save(spool, w.scope) != nil {
				out.CleanupPending = true
			}
		}
		if !marker.matches(base) || base.RemoveAll(marker.Name) != nil {
			out.CleanupPending = true
		}
	}()
	if station {
		if e = marker.save(spool, w.scope); e != nil {
			return e
		}
	}
	if e = stageProgram(w, req, g, p, dir, check); e != nil {
		return e
	}
	if e = step(); e != nil {
		return e
	}
	if e = extractRunner(dir); e != nil {
		return e
	}
	runtime := filepath.Join(dir, "python")
	work := filepath.Join(dir, "work")
	runner := agenthost.WindowsConfig{Pythonw: filepath.Join(runtime, "pythonw.exe"), Helper: filepath.Join(dir, "windows_agent_host.pyw"), Spool: spool}
	prog := filepath.Join(work, filepath.FromSlash(p.Program))
	argv := []string{prog}
	if strings.EqualFold(filepath.Ext(prog), ".py") {
		// Embedded Python's ._pth omits script directories. Enable local
		// imports in the sandbox only, without changing broker resolution.
		const bootstrap = `import os,runpy,sys;sys.argv=sys.argv[1:];sys.path[:0]=[os.path.dirname(sys.argv[0]),os.getcwd()];runpy.run_path(sys.argv[0],run_name="__main__")`
		argv = []string{filepath.Join(runtime, "python.exe"), "-B", "-X", "utf8", "-c", bootstrap, prog}
	}
	if e = step(); e != nil {
		return e
	}
	// The host rechecks the foreground session after staging and throughout
	// execution. Do not hold the owner's approval lock while the child runs.
	confirm := func() error {
		if err := check(); err != nil {
			return err
		}
		if w.confirmPublication != nil {
			if w.confirmPublication() != nil {
				return tooltask.ErrDenied
			}
			if w.releasePublication != nil {
				w.releasePublication()
			}
		}
		return nil
	}
	if e = confirm(); e != nil {
		return e
	}
	nextCheck := time.Now().Add(time.Second)
	run, stop := context.WithTimeout(ctx, time.Duration(p.Seconds)*time.Second)
	defer stop()
	// Wait for the broker before dropping either mount. Poll the same private
	// task record for cancellation; the submitter never launches a second job.
	type finished struct {
		code int
		err  error
	}
	done := make(chan finished, 1)
	go func() {
		code, err := agenthost.RunProjectArgv(run, runner, runtime, work, id, append(argv, args...))
		done <- finished{code, err}
	}()
	timer := time.NewTicker(150 * time.Millisecond)
	defer timer.Stop()
	var final finished
wait:
	for {
		select {
		case final = <-done:
			break wait
		case <-timer.C:
			if w.confirmPublication != nil && !time.Now().Before(nextCheck) {
				e = confirm()
				nextCheck = time.Now().Add(time.Second)
			} else {
				e = check()
			}
			if e != nil {
				stop()
				<-done
				break wait
			}
		}
	}
	// Request contains arguments and local paths. Only the result and logs
	// are retained for the owner; callers cannot supply a spool path.
	if err := base.Remove(filepath.Join(id, "request.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		out.CleanupPending = true
	}
	if data, err := base.ReadFile(filepath.Join(id, "result.json")); err == nil {
		var info struct {
			ProfileCleanupFailed bool `json:"profile_cleanup_failed"`
		}
		if json.Unmarshal(data, &info) == nil && info.ProfileCleanupFailed {
			out.CleanupPending = true
		}
	}
	if e != nil {
		return e
	}
	if final.err != nil {
		return final.err
	}
	if e = check(); e != nil {
		return e
	}
	logs := filepath.Join(spool, id)
	key, e := rootIdentity(logs)
	if e != nil {
		return e
	}
	logRoot := selectedRoot{Path: logs, Identity: key}
	var artifacts []tooltask.Artifact
	for _, stream := range []string{"stdout", "stderr"} {
		f, _, e := logRoot.openFile(w.scope, streamFile(stream))
		if e != nil {
			return e
		}
		digest, e := pinnedSHA256(f, f.Size, check)
		f.Close()
		if e != nil {
			return e
		}
		artifacts = append(artifacts, tooltask.Artifact{Ref: stream, Bytes: f.Size, SHA256: digest})
	}
	out.Artifacts = artifacts
	out.Process = &tooltask.ProcessResult{ExitCode: final.code}
	return nil
}

func streamFile(stream string) string {
	if stream == "stdout" {
		return "output.log"
	}
	return "stderr.log"
}

type processPage struct {
	Task      string `json:"process_task"`
	Stream    string `json:"stream"`
	Offset    int64  `json:"offset"`
	Length    *int64 `json:"length,omitempty"`
	PageBytes *int64 `json:"page_bytes,omitempty"`
	Encoding  string `json:"encoding,omitempty"`
}

func (a Access) readProcess(ctx context.Context, w workspace, req tooltask.Request, binary string, check func() error) (string, any, any, error) {
	var q processPage
	if len(binary) != 64 || len(req.Resources) != 1 || tooltask.Decode(req.Parameters, &q) != nil || !idPattern.MatchString(q.Task) || q.Stream != "stdout" && q.Stream != "stderr" {
		return "", nil, nil, tooltask.ErrInvalid
	}
	w.receiptOnly = true
	svc, e := a.changeService(binary, w, nil)
	if e != nil {
		return "", nil, nil, e
	}
	defer svc.Store.Close()
	r := svc.Run(ctx, tooltask.Request{Protocol: tooltask.Protocol, Caller: a.Caller, Tool: ID, TaskID: q.Task, Action: "status"})
	if r.Operation != ProcessRun || r.Process == nil || len(r.Artifacts) != 2 || r.State != "completed" && r.State != "failed" {
		return "", nil, nil, tooltask.ErrDenied
	}
	job, e := svc.Store.ComponentJob(ctx, ID, a.Caller, q.Task)
	var original tooltask.Request
	if e != nil || tooltask.Decode(job.Arguments, &original) != nil || !slices.Equal(original.Resources, req.Resources) {
		return "", nil, nil, tooltask.ErrDenied
	}
	spool, id := processSpool(w, binary, q.Task)
	dir := filepath.Join(spool, id)
	key, e := rootIdentity(dir)
	if e != nil {
		return "", nil, nil, tooltask.ErrChanged
	}
	logs := selectedRoot{Path: dir, Identity: key}
	page, e := agenthost.PageDirectories(w.scope, w.directories, agenthost.DirectoryQuery{})
	if e != nil {
		return "", nil, nil, e
	}
	p := readParams{Path: streamFile(q.Stream), Offset: q.Offset, Length: q.Length, PageBytes: q.PageBytes, Encoding: q.Encoding, IncludeSHA256: true}
	raw, _ := json.Marshal(p)
	result, more, e := logs.read(page.Version, raw, check)
	if e != nil {
		return "", nil, nil, e
	}
	fields := result.(map[string]any)
	if !slices.ContainsFunc(r.Artifacts, func(a tooltask.Artifact) bool {
		return a.Ref == q.Stream && a.SHA256 == fields["file_sha256"] && a.Bytes == fields["file_bytes"]
	}) {
		return "", nil, nil, tooltask.ErrChanged
	}
	delete(fields, "path")
	fields["process_task"], fields["stream"] = q.Task, q.Stream
	if more != nil {
		next := more.(readParams)
		q.Offset, q.Length = next.Offset, next.Length
		more = q
	}
	return page.Version, result, more, nil
}
