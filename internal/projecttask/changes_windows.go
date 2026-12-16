package projecttask

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workspacefs"
)

// A durable task binds the exact input by digest. The submitted bytes never
// enter the ledger, the effective parameters or a status response.
type changeSpec struct {
	ResumeFrom      string        `json:"resume_from,omitempty"`
	Batch           *treeBatch    `json:"batch,omitempty"`
	Transfer        *copyTransfer `json:"transfer,omitempty"`
	Source          string        `json:"source,omitempty"`
	ResourceVersion string        `json:"resource_version,omitempty"`
	Permanent       bool          `json:"permanent,omitempty"`
	Confirmation    string        `json:"confirmation,omitempty"`
	Directory       *treeSpec     `json:"directory,omitempty"`
	RestoreID       string        `json:"restore_id,omitempty"`
	Upload          *uploadSpec   `json:"upload,omitempty"`
	Path            string        `json:"path"`
	Parents         bool          `json:"parents,omitempty"`
	Expected        string        `json:"expected_sha256,omitempty"`
	Offset          int64         `json:"offset,omitempty"`
	Length          *int64        `json:"length,omitempty"`
	Digest          string        `json:"input_sha256,omitempty"`
	Bytes           int64         `json:"input_bytes"`
}

func normalizeChange(req tooltask.Request) (tooltask.Request, []byte, error) {
	var p changeSpec
	if !utf8.Valid(req.Parameters) {
		return req, nil, tooltask.ErrInvalid
	}
	var data []byte
	switch req.Operation {
	case ProcessRun:
		return normalizeProcess(req)
	case "server_copy", "server_move", "server_rename":
		var f struct {
			ResumeFrom      json.RawMessage `json:"resume_from"`
			Directory       json.RawMessage `json:"directory"`
			Batch           json.RawMessage `json:"batch"`
			Transfer        json.RawMessage `json:"transfer"`
			Source          string          `json:"source"`
			Path            string          `json:"path"`
			Expected        string          `json:"expected_sha256"`
			ResourceVersion string          `json:"resource_version"`
		}
		if tooltask.Decode(req.Parameters, &f) != nil {
			return req, nil, tooltask.ErrInvalid
		}
		for _, v := range []string{f.Expected, f.ResourceVersion} {
			if b, e := hex.DecodeString(v); e != nil || len(b) != sha256.Size {
				return req, nil, tooltask.ErrInvalid
			}
		}
		if f.ResumeFrom != nil && (req.Operation != "server_move" || json.Unmarshal(f.ResumeFrom, &p.ResumeFrom) != nil || !idPattern.MatchString(p.ResumeFrom) || req.TaskID == p.ResumeFrom) {
			return req, nil, tooltask.ErrInvalid
		}
		if isRelocation(req.Operation) && (f.Transfer != nil || f.Batch != nil) {
			return req, nil, tooltask.ErrInvalid
		}
		if f.Directory != nil {
			p.Directory = &treeSpec{}
			if tooltask.Decode(f.Directory, p.Directory) != nil || p.Directory.Entries < 1 || !p.Directory.Recursive && p.Directory.Entries != 1 {
				return req, nil, tooltask.ErrInvalid
			}
		}
		if !validChangePath(f.Source) {
			return req, nil, tooltask.ErrDenied
		}
		p.Source, p.Path, p.Expected, p.ResourceVersion = f.Source, f.Path, strings.ToLower(f.Expected), strings.ToLower(f.ResourceVersion)
		if f.Batch != nil {
			p.Batch = &treeBatch{PageEntries: 200}
			if p.Directory == nil || tooltask.Decode(f.Batch, p.Batch) != nil || !p.Batch.valid(p.Directory.Entries) {
				return req, nil, tooltask.ErrInvalid
			}
		}
		if f.Transfer != nil {
			p.Transfer = &copyTransfer{Total: -1, PageBytes: 8 << 20}
			if p.Directory != nil || tooltask.Decode(f.Transfer, p.Transfer) != nil || !p.Transfer.valid() {
				return req, nil, tooltask.ErrInvalid
			}
			if !p.Transfer.Probe && !p.Transfer.Abort {
				p.Bytes = min(p.Transfer.PageBytes, p.Transfer.Total-p.Transfer.Offset)
			}
		}
	case "server_delete", "server_restore":
		var f struct {
			Path         string          `json:"path"`
			Expected     string          `json:"expected_sha256"`
			Directory    json.RawMessage `json:"directory"`
			Permanent    json.RawMessage `json:"permanent"`
			Confirmation json.RawMessage `json:"confirmation"`
			RestoreID    json.RawMessage `json:"restore_id"`
		}
		if tooltask.Decode(req.Parameters, &f) != nil {
			return req, nil, tooltask.ErrInvalid
		}
		decoded, err := hex.DecodeString(f.Expected)
		if err != nil || len(decoded) != sha256.Size {
			return req, nil, tooltask.ErrInvalid
		}
		p.Path, p.Expected = f.Path, strings.ToLower(f.Expected)
		if f.Directory != nil {
			p.Directory = &treeSpec{}
			if tooltask.Decode(f.Directory, p.Directory) != nil || p.Directory.Entries < 1 || !p.Directory.Recursive && p.Directory.Entries != 1 {
				return req, nil, tooltask.ErrInvalid
			}
		}
		if req.Operation == "server_delete" {
			if f.RestoreID != nil {
				return req, nil, tooltask.ErrInvalid
			}
			if f.Permanent != nil && (string(f.Permanent) == "null" || json.Unmarshal(f.Permanent, &p.Permanent) != nil) {
				return req, nil, tooltask.ErrInvalid
			}
			if p.Permanent {
				if json.Unmarshal(f.Confirmation, &p.Confirmation) != nil {
					return req, nil, tooltask.ErrInvalid
				}
				if b, e := hex.DecodeString(p.Confirmation); e != nil || len(b) != sha256.Size {
					return req, nil, tooltask.ErrInvalid
				}
			} else {
				if f.Confirmation != nil {
					return req, nil, tooltask.ErrInvalid
				}
				p.RestoreID = req.TaskID
			}
		} else if f.Permanent != nil || f.Confirmation != nil || json.Unmarshal(f.RestoreID, &p.RestoreID) != nil || !idPattern.MatchString(p.RestoreID) || p.RestoreID == req.TaskID {
			return req, nil, tooltask.ErrInvalid
		}
	case "server_mkdir":
		var m struct {
			Path    string `json:"path"`
			Parents bool   `json:"parents"`
		}
		if tooltask.Decode(req.Parameters, &m) != nil {
			return req, nil, tooltask.ErrInvalid
		}
		p.Path, p.Parents = m.Path, m.Parents
	default:
		var f struct {
			Upload   json.RawMessage `json:"upload"`
			Path     string          `json:"path"`
			Content  *string         `json:"content"`
			Encoding string          `json:"encoding"`
			Expected *string         `json:"expected_sha256"`
			Offset   *int64          `json:"offset"`
			Length   *int64          `json:"length"`
		}
		if tooltask.Decode(req.Parameters, &f) != nil || f.Content == nil {
			return req, nil, tooltask.ErrInvalid
		}
		p.Path = f.Path
		switch req.Operation {
		case "server_edit":
			if f.Expected == nil {
				return req, nil, tooltask.ErrInvalid
			}
			decoded, err := hex.DecodeString(*f.Expected)
			if err != nil || len(decoded) != sha256.Size {
				return req, nil, tooltask.ErrInvalid
			}
			p.Expected = strings.ToLower(*f.Expected)
			if f.Offset != nil {
				p.Offset = *f.Offset
			}
			p.Length = f.Length
			if p.Offset < 0 || p.Length != nil && *p.Length < 0 {
				return req, nil, tooltask.ErrInvalid
			}
		case "server_write":
			if f.Expected != nil || f.Offset != nil || f.Length != nil {
				return req, nil, tooltask.ErrInvalid
			}
		default:
			return req, nil, tooltask.ErrInvalid
		}
		switch f.Encoding {
		case "", "utf8":
			data = []byte(*f.Content)
		case "base64":
			var err error
			data, err = base64.StdEncoding.Strict().DecodeString(*f.Content)
			if err != nil {
				return req, nil, tooltask.ErrInvalid
			}
		default:
			return req, nil, tooltask.ErrInvalid
		}
		// A malformed upload must not silently become a whole-file write.
		if f.Upload != nil {
			p.Upload = &uploadSpec{}
			if tooltask.Decode(f.Upload, p.Upload) != nil || !p.Upload.valid(int64(len(data))) {
				return req, nil, tooltask.ErrInvalid
			}
		}
		sum := sha256.Sum256(data)
		p.Digest, p.Bytes = hex.EncodeToString(sum[:]), int64(len(data))
	}
	if !validChangePath(p.Path) {
		return req, nil, tooltask.ErrDenied
	}
	req.Parameters, _ = json.Marshal(p)
	return req, data, nil
}

func validChangePath(name string) bool {
	return name != "." && fs.ValidPath(name) && !strings.ContainsAny(name, "\\*?<>\"|") && publicPath(filepath.FromSlash(name))
}

// The first root supplies the source. A second, distinct root names the
// destination. Single-root changes, including local copies, use one ID.
func validChangeRoots(req tooltask.Request) bool {
	return len(req.Resources) == 1 || (req.Operation == "server_copy" || req.Operation == "server_move") && len(req.Resources) == 2 && req.Resources[0] != req.Resources[1]
}

func (a Access) changeWorkspace(expected string) (workspace, error) {
	w, err := a.snapshot()
	if err != nil {
		return w, err
	}
	page, err := agenthost.PageDirectories(w.scope, w.directories, agenthost.DirectoryQuery{})
	if err != nil || expected != "" && expected != page.Version {
		return w, tooltask.ErrChanged
	}
	return w, nil
}

// Order the final cancellation checkpoint and publication against cancel
// requests across tool processes. Don't hold this gate while streaming.
func (a Access) lockChanges() (func(), error) {
	state, err := a.statePath()
	if err != nil {
		return nil, err
	}
	return hostfile.Lock(filepath.Join(state, "component-tasks", ID, "changes", "publish.lock"))
}

func (a Access) resolveChange(w workspace, req tooltask.Request, data []byte, binary string, store *pluginhost.Store, observe func(string)) (tooltask.Plan, error) {
	var p changeSpec
	var plan tooltask.Plan
	if req.Operation == ProcessRun {
		return a.resolveProcess(w, req, data, binary, store)
	}
	if !validChangeRoots(req) || tooltask.Decode(req.Parameters, &p) != nil {
		return plan, tooltask.ErrInvalid
	}
	g, ok := w.roots[req.Resources[len(req.Resources)-1]]
	right := map[string]string{"server_mkdir": "mkdir", "server_write": "create", "server_copy": "create", "server_rename": "create", "server_move": "create", "server_edit": "edit", "server_delete": "delete", "server_restore": "restore"}[req.Operation]
	if !ok || right == "" {
		return plan, tooltask.ErrDenied
	}
	// A connected host grants a specific operation and object kind. Its
	// approval must never imply general create, mkdir or standalone move.
	transfer := req.Operation == "server_copy" || isRelocation(req.Operation)
	kind := "_file"
	if p.Directory != nil {
		kind = "_directory"
	}
	// Status re-resolves the saved request without a commit pipe. It may
	// use the exact station right, but can never execute the plan.
	guardedTransfer := transfer && len(req.Resources) == 1 && slices.Contains(g.Allow, strings.TrimPrefix(req.Operation, "server_")+kind) && (w.confirmPublication != nil || w.receiptOnly)
	if transfer && w.confirmPublication != nil && !guardedTransfer {
		return plan, tooltask.ErrDenied
	}
	if p.Permanent {
		if right != "delete" || p.RestoreID != "" || !g.permanentAllowed(p.Directory == nil, p.recursive(), w.confirmPublication != nil) {
			return plan, tooltask.ErrDenied
		}
	} else if right == "delete" || right == "restore" {
		kind := right + "_file"
		if p.Directory != nil {
			kind = right + "_directory"
		}
		// The station protocol requires the exact kind. Legacy CLI grants
		// keep their old meanings outside the guarded entrypoint.
		if !slices.Contains(g.Allow, "read") || !slices.Contains(g.Allow, kind) && (w.confirmPublication != nil || !slices.Contains(g.Allow, right)) {
			return plan, tooltask.ErrDenied
		}
	} else if !guardedTransfer && !slices.Contains(g.Allow, right) || right == "edit" && !slices.Contains(g.Allow, "read") {
		return plan, tooltask.ErrDenied
	}
	var source selectedRoot
	if req.Operation == "server_copy" || isRelocation(req.Operation) {
		source = w.roots[req.Resources[0]]
		if !slices.Contains(source.Allow, "read") || !validChangePath(p.Source) {
			return plan, tooltask.ErrDenied
		}
	}
	if isRelocation(req.Operation) {
		need := strings.TrimPrefix(req.Operation, "server_")
		if !guardedTransfer && !slices.Contains(source.Allow, need) {
			return plan, tooltask.ErrDenied
		}
		from, to := filepath.Join(source.Path, filepath.FromSlash(p.Source)), filepath.Join(g.Path, filepath.FromSlash(p.Path))
		sameParent := strings.EqualFold(filepath.Dir(from), filepath.Dir(to))
		if (req.Operation == "server_rename") != sameParent || overlaps(from, to) {
			return plan, tooltask.ErrInvalid
		}
	}
	if p.Directory != nil && (req.Operation == "server_copy" || isRelocation(req.Operation)) {
		if !source.canReadTree(p.Directory.Recursive) || (!guardedTransfer && !slices.Contains(g.Allow, "mkdir")) || p.Directory.Recursive && !slices.Contains(g.Allow, "recursive") {
			return plan, tooltask.ErrDenied
		}
		if overlaps(filepath.Join(source.Path, filepath.FromSlash(p.Source)), filepath.Join(g.Path, filepath.FromSlash(p.Path))) {
			return plan, tooltask.ErrInvalid
		}
	} else if !p.Permanent && p.Directory != nil && !g.treeAllowed(right, p.Directory.Recursive) {
		return plan, tooltask.ErrDenied
	}
	plan.Authorization = w.scope
	plan.Effective, _ = json.Marshal(p)
	plan.Check = func() bool {
		if a.checkRevision(context.Background(), w.revision) != nil {
			return false
		}
		if len(req.Resources) == 2 {
			if id, e := rootIdentity(source.Path); e != nil || id != source.Identity {
				return false
			}
		}
		current, err := rootIdentity(g.Path)
		return err == nil && current == g.Identity
	}
	plan.Execute = func(ctx context.Context, checkpoint func(tooltask.Progress) error) tooltask.Outcome {
		if w.receiptOnly {
			return tooltask.Outcome{ErrorCode: "access_denied"}
		}
		out := tooltask.Outcome{Progress: tooltask.Progress{Unit: "bytes"}}
		progress := func(next tooltask.Progress) error {
			out.Progress = next
			if next.Processed == next.Total {
				return nil
			}
			return checkpoint(next)
		}
		commit := func(fn func() error) error {
			unlock, err := a.lockChanges()
			if err != nil {
				return err
			}
			defer unlock()
			if err = checkpoint(out.Progress); err != nil {
				return err
			}
			// Ask the connected host only after staging. Its check may need
			// the registry, so never call it while holding that registry lock.
			if w.confirmPublication != nil {
				if err := w.confirmPublication(); err != nil {
					return tooltask.ErrDenied
				}
				// Let the owner revoke between individual irreversible steps.
				if p.Permanent && w.releasePublication != nil {
					defer w.releasePublication()
				}
			}
			return a.withRegistry(false, func(_ string, r registry) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if sumJSON(r) != w.revision {
					return tooltask.ErrDenied
				}
				return fn()
			})
		}
		journal := publication{ctx: ctx, store: store, caller: a.Caller, task: req.TaskID, key: publicationKey(w, req, binary, p), observe: observe}
		var err error
		if p.Permanent {
			err = a.purge(w, req, g, p, &out, checkpoint, commit, &journal)
		} else if isRelocation(req.Operation) {
			err = a.relocate(w, req, binary, source, g, p, &out, checkpoint, commit, &journal)
		} else if p.Directory != nil && req.Operation == "server_copy" {
			err = a.copyTree(w, req, binary, source, g, p, &out, checkpoint, commit, &journal)
		} else if p.Directory != nil {
			err = a.moveTree(w, req, binary, g, p, &out, checkpoint, commit, &journal)
		} else if req.Operation == "server_copy" {
			err = a.copyFile(w, req, binary, source, g, p, checkpoint, commit, &journal, &out)
		} else if p.Upload != nil {
			err = a.upload(w, req, binary, g, p, bytes.NewReader(data), nil, &out, checkpoint, commit, &journal)
		} else if right == "mkdir" {
			out.Progress = tooltask.Progress{Unit: "directories", Total: 1}
			err = g.mkdir(p, commit)
			if err == nil {
				out.Progress.Processed = 1
			}
		} else {
			var artifact tooltask.Artifact
			switch req.Operation {
			case "server_delete", "server_restore":
				artifact, err = a.recycle(w, req, binary, g, p, progress, commit, &journal)
			default:
				artifact, err = g.writeFile(p, bytes.NewReader(data), progress, commit, &journal)
			}
			if err == nil {
				out.Artifacts = []tooltask.Artifact{artifact}
			}
		}
		switch {
		case err == nil:
		case errors.Is(err, tooltask.ErrCancelled), errors.Is(err, context.Canceled):
			out.ErrorCode = "cancelled"
		case errors.Is(err, errNotEmpty), errors.Is(err, errTreeBlocked), errors.Is(err, errTreeVolume):
			out.ErrorCode = err.Error()
		case errors.Is(err, errExists), errors.Is(err, os.ErrExist):
			out.ErrorCode = "already_exists"
		case errors.Is(err, errMissing):
			out.ErrorCode = "not_found"
		case errors.Is(err, errClosed):
			out.ErrorCode = "upload_closed"
		case errors.Is(err, errRecovery):
			out.ErrorCode = "recovery_required"
		case errors.Is(err, tooltask.ErrChanged):
			out.ErrorCode = "resource_changed"
		case errors.Is(err, tooltask.ErrInvalid):
			out.ErrorCode = "invalid_request"
		case errors.Is(err, tooltask.ErrDenied):
			out.ErrorCode = "access_denied"
		default:
			out.ErrorCode = "write_failed"
		}
		if p.Permanent && len(out.Manifest) > 0 && out.ErrorCode != "" && out.ErrorCode != "recovery_required" {
			out.Continuation = purgeContinuation(p, out.ErrorCode)
			if out.ErrorCode != "cancelled" {
				out.ErrorCode = ""
			}
		}
		return out
	}
	return plan, nil
}

func (a Access) changeService(binary string, w workspace, data []byte) (tooltask.Service, error) {
	var service tooltask.Service
	scope, err := a.scope()
	if err != nil {
		return service, err
	}
	state, err := a.statePath()
	if err != nil {
		return service, err
	}
	ledger := filepath.Join(state, "component-tasks", ID, "changes", scope)
	dir, err := workspacefs.EnsurePath(ledger)
	if err != nil {
		return service, err
	}
	defer dir.Close()
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		name := "plugins.sqlite" + suffix
		st, err := dir.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return service, tooltask.ErrDenied
		}
		f, err := workspacefs.OpenRegular(dir, name)
		if err != nil {
			return service, tooltask.ErrDenied
		}
		_, err = identity(f, filepath.Join(ledger, name))
		f.Close()
		if err != nil {
			return service, err
		}
	}
	store, err := pluginhost.OpenStore(ledger, "local-owner")
	if err != nil {
		return service, err
	}
	return tooltask.Service{Store: store, Caller: a.Caller, Tool: ID, Version: "1", Digest: binary, ConfigRevision: "1", Resolve: func(req tooltask.Request) (tooltask.Plan, error) {
		return a.resolveChange(w, req, data, binary, store, nil)
	}}, nil
}

// ChangeTask is used by the approved child only. Status and cancel recover
// the stored request without ever scheduling the effect a second time.
func (a Access) ChangeTask(ctx context.Context, req tooltask.Request, expected, binary string) (tooltask.Receipt, error) {
	if !idPattern.MatchString(req.TaskID) {
		return tooltask.Receipt{}, tooltask.ErrInvalid
	}
	return a.changeTask(ctx, req, expected, binary, nil, nil)
}

func stationFileChange(req tooltask.Request) bool {
	if req.Action != "submit" || len(req.Resources) != 1 {
		return false
	}
	switch req.Operation {
	case ProcessRun:
		return req.Caller == "station" && req.Resources[0] == "projects"
	case "server_mkdir", "server_write", "server_edit":
		return true
	case "server_copy", "server_rename", "server_move":
		// Only one approved root. Cross-volume continuation belongs to
		// standalone tasks and must not reference a different host turn.
		var p struct {
			Resume json.RawMessage `json:"resume_from"`
		}
		return json.Unmarshal(req.Parameters, &p) == nil && p.Resume == nil
	case "server_delete", "server_restore":
		// A permanent request must explicitly opt in with a preview digest.
		// normalizeChange validates the digest encoding and exact field set.
		var p struct {
			Path         string          `json:"path"`
			Expected     string          `json:"expected_sha256"`
			Restore      string          `json:"restore_id,omitempty"`
			Permanent    json.RawMessage `json:"permanent,omitempty"`
			Confirmation json.RawMessage `json:"confirmation,omitempty"`
			Directory    *treeSpec       `json:"directory,omitempty"`
		}
		if tooltask.Decode(req.Parameters, &p) != nil || p.Path == "" || p.Expected == "" || (req.Operation == "server_restore") != (p.Restore != "") {
			return false
		}
		if p.Permanent != nil || p.Confirmation != nil {
			return req.Operation == "server_delete" && string(p.Permanent) == "true" && p.Confirmation != nil
		}
		return true
	}
	return false
}

// Stored requests use changeSpec, not the raw parameters. Keep the same
// boundary for cancel/recover even when a ledger also has standalone jobs.
func stationSavedChange(req tooltask.Request) bool {
	if req.Operation != "server_delete" && req.Operation != "server_restore" {
		return stationFileChange(req)
	}
	var p changeSpec
	if req.Action != "submit" || len(req.Resources) != 1 || tooltask.Decode(req.Parameters, &p) != nil || p.Expected == "" || !validChangePath(p.Path) {
		return false
	}
	if d := p.Directory; d != nil && (d.Entries < 1 || !d.Recursive && d.Entries != 1) {
		return false
	}
	allowed := changeSpec{Path: p.Path, Expected: p.Expected, RestoreID: p.RestoreID, Directory: p.Directory}
	if p.Permanent {
		allowed.Permanent, allowed.Confirmation = true, p.Confirmation
		digest, err := hex.DecodeString(p.Confirmation)
		return req.Operation == "server_delete" && p.RestoreID == "" && err == nil && len(digest) == sha256.Size && sumJSON(p) == sumJSON(allowed)
	}
	return p.RestoreID != "" && (req.Operation == "server_delete") == (p.RestoreID == req.TaskID) && sumJSON(p) == sumJSON(allowed)
}

func stationChangeKey(req tooltask.Request, p changeSpec) string {
	// The deletion's own task ID is assigned only after reserving the
	// checkpoint key. On restore the source ID is part of the caller input.
	if req.Operation == "server_delete" {
		p.RestoreID = ""
	}
	return sumJSON([]any{req.Operation, req.Resources, p})
}

// FileChangeKey validates and canonicalizes a station request before the
// host reserves its checkpoint. A probe reads a changing position and must
// not be deduplicated as a file mutation.
func FileChangeKey(req tooltask.Request) (key string, probe bool, err error) {
	if !stationFileChange(req) {
		return "", false, tooltask.ErrInvalid
	}
	normalized, _, err := normalizeChange(req)
	if err != nil {
		return "", false, err
	}
	if req.Operation == ProcessRun {
		var spec processSpec
		if tooltask.Decode(normalized.Parameters, &spec) != nil {
			return "", false, tooltask.ErrInvalid
		}
		return stationProcessKey(req, spec), false, nil
	}
	var p changeSpec
	if tooltask.Decode(normalized.Parameters, &p) != nil {
		return "", false, tooltask.ErrInvalid
	}
	transfer := p.transferSpec()
	return stationChangeKey(req, p), transfer != nil && transfer.Probe, nil
}

// CommitChallenge is exchanged only on the launching host's private pipes.
type CommitChallenge struct {
	TaskID   string `json:"commit_task"`
	Nonce    string `json:"nonce"`
	Released bool   `json:"released,omitempty"`
}

// GuardedChangeTask requires a fresh decision on the private parent pipe
// before publishing any prepared file or creating directories.
func (a Access) GuardedChangeTask(ctx context.Context, req tooltask.Request, expected, binary string, confirm func() error) (tooltask.Receipt, error) {
	return a.GuardedChangeSteps(ctx, req, expected, binary, confirm, nil)
}

// GuardedChangeSteps releases the station approval lock after each
// confirmed permanent operation. A subsequent step needs a fresh decision.
func (a Access) GuardedChangeSteps(ctx context.Context, req tooltask.Request, expected, binary string, confirm func() error, release func()) (tooltask.Receipt, error) {
	if confirm == nil || expected == "" || a.Session == "" || req.Caller != a.Caller || !idPattern.MatchString(req.TaskID) {
		return tooltask.Receipt{}, tooltask.ErrDenied
	}
	control := (req.Action == "cancel" || req.Action == "recover") && req.Operation == "" && req.Parameters == nil && req.Resources == nil
	if req.Protocol != tooltask.Protocol || req.Tool != ID || (!control && !stationFileChange(req)) {
		return tooltask.Receipt{}, tooltask.ErrInvalid
	}
	return a.changeTask(ctx, req, expected, binary, confirm, release)
}

func (a Access) changeTask(ctx context.Context, req tooltask.Request, expected, binary string, confirm func() error, release func()) (tooltask.Receipt, error) {
	w, err := a.changeWorkspace(expected)
	w.confirmPublication, w.releasePublication = confirm, release
	var data []byte
	if err == nil && req.Action == "submit" {
		req, data, err = normalizeChange(req)
	}
	if err != nil {
		return tooltask.Receipt{Protocol: tooltask.Protocol, TaskID: req.TaskID, Caller: a.Caller, Tool: ID, State: "rejected", Outcome: tooltask.Outcome{ErrorCode: err.Error()}}, nil
	}
	w.receiptOnly = req.Action == "status"
	service, err := a.changeService(binary, w, data)
	if err != nil {
		return tooltask.Receipt{}, err
	}
	defer service.Store.Close()
	// A connected control cannot select a different, unguarded operation.
	// Inspect the persisted submit binding, never arguments from the control.
	if confirm != nil && req.Action != "submit" {
		job, e := service.Store.ComponentJob(ctx, ID, a.Caller, req.TaskID)
		var original tooltask.Request
		if e != nil || tooltask.Decode(job.Arguments, &original) != nil || !stationSavedChange(original) || (original.Operation == ProcessRun && req.Action == "recover") || original.TaskID != req.TaskID || original.Caller != a.Caller || original.Tool != ID {
			return tooltask.Receipt{}, tooltask.ErrDenied
		}
	}
	if req.Action == "recover" {
		return a.purgeProgress(ctx, w, service, a.recoverPublication(ctx, w, req, service)), nil
	}
	if req.Action == "submit" && (req.Operation == "server_delete" || req.Operation == "server_move") {
		var p changeSpec
		if tooltask.Decode(req.Parameters, &p) != nil {
			return tooltask.Receipt{}, tooltask.ErrInvalid
		}
		if p.Permanent || req.Operation == "server_move" {
			unlock, e := a.purgeLock(req.TaskID, false)
			if e != nil {
				return tooltask.Receipt{}, e
			}
			defer unlock()
		}
	}
	if req.Action == "cancel" {
		unlock, e := a.lockChanges()
		if e != nil {
			return tooltask.Receipt{}, e
		}
		defer unlock()
		if confirm != nil && confirm() != nil {
			return tooltask.Receipt{}, tooltask.ErrDenied
		}
	}
	return a.purgeProgress(ctx, w, service, service.Run(ctx, req)), nil
}

// VerifyChange never submits or cancels. Only reproduce the private receipt
// for this exact invocation, then check newly published output from disk.
func (a Access) VerifyChange(ctx context.Context, req tooltask.Request, expected, binary string, child tooltask.Receipt) (tooltask.Receipt, error) {
	var empty tooltask.Receipt
	w, err := a.changeWorkspace(expected)
	if err != nil {
		return empty, err
	}
	if child.Protocol != tooltask.Protocol || child.Caller != a.Caller || child.Tool != ID || child.TaskID != req.TaskID {
		return empty, tooltask.ErrChanged
	}
	if child.State == "rejected" {
		if !slices.Contains([]string{"access_denied", "invalid_request", "task_not_found", "task_conflict", "resource_changed", "ledger_error", "interrupted"}, child.ErrorCode) {
			return empty, tooltask.ErrChanged
		}
		return tooltask.Receipt{Protocol: tooltask.Protocol, Caller: a.Caller, Tool: ID, TaskID: req.TaskID, State: "rejected", Outcome: tooltask.Outcome{ErrorCode: child.ErrorCode}}, nil
	}
	w.receiptOnly = true
	service, err := a.changeService(binary, w, nil)
	if err != nil {
		return empty, err
	}
	defer service.Store.Close()
	probe := tooltask.Request{Protocol: tooltask.Protocol, TaskID: req.TaskID, Caller: a.Caller, Tool: ID, Action: "status"}
	verified := a.purgeProgress(ctx, w, service, service.Run(ctx, probe))
	if req.Action == "submit" {
		normalized, _, e := normalizeChange(req)
		if e != nil || !validChangeRoots(req) || child.Operation != req.Operation {
			return empty, tooltask.ErrChanged
		}
		job, e := service.Store.ComponentJob(ctx, ID, a.Caller, req.TaskID)
		var bound tooltask.Request
		if e != nil || tooltask.Decode(job.Arguments, &bound) != nil || !slices.Equal(bound.Resources, req.Resources) || bound.Operation != req.Operation {
			return empty, tooltask.ErrChanged
		}
		var want, got changeSpec
		if req.Operation == ProcessRun {
			// SQLite can canonicalize the argument object's key order.
			var requested, saved processSpec
			if tooltask.Decode(normalized.Parameters, &requested) != nil || tooltask.Decode(bound.Parameters, &saved) != nil || requested != saved {
				return empty, tooltask.ErrChanged
			}
		} else if tooltask.Decode(normalized.Parameters, &want) != nil || tooltask.Decode(bound.Parameters, &got) != nil || sumJSON(want) != sumJSON(got) {
			return empty, tooltask.ErrChanged
		}
		verified.Reused = child.Reused
		if req.Operation != ProcessRun && verified.State == "completed" && !verified.Reused {
			g := w.roots[req.Resources[len(req.Resources)-1]]
			if want.Permanent {
				if e := verifyPurge(w, req, g, want, verified); e != nil {
					return empty, e
				}
			} else if child.Operation == "server_mkdir" {
				dir, e := g.openDir(want.Path)
				if e != nil {
					return empty, e
				}
				dir.Close()
			} else if isRelocation(child.Operation) {
				if e := a.verifyRelocation(ctx, w, req, want, verified); e != nil {
					return empty, e
				}
			} else if want.Directory != nil && child.Operation == "server_copy" {
				if e := a.verifyCopyTree(ctx, w, g, want, verified); e != nil {
					return empty, e
				}
			} else if want.Directory != nil {
				if e := a.verifyTree(ctx, w, req, binary, g, want, verified); e != nil {
					return empty, e
				}
			} else if child.Operation == "server_delete" {
				if err := a.verifyDeleted(ctx, w, binary, g, want, verified); err != nil {
					return empty, err
				}
			} else {
				f, _, e := g.openFile(expected, want.Path)
				if e != nil {
					return empty, e
				}
				defer f.Close()
				digest, e := pinnedSHA256(f, f.Size, func() error { return a.checkRevision(ctx, w.revision) })
				if e != nil {
					return empty, e
				}
				actual := tooltask.Artifact{Ref: "output", Bytes: f.Size, SHA256: digest}
				inputDigest := want.Digest
				if (child.Operation == "server_restore" || child.Operation == "server_copy") && digest != want.Expected {
					return empty, tooltask.ErrChanged
				}
				if want.Upload != nil {
					inputDigest = want.Upload.SHA256
				}
				if len(verified.Artifacts) != 1 || verified.Artifacts[0] != actual || child.Operation == "server_write" && actual.SHA256 != inputDigest {
					return empty, tooltask.ErrChanged
				}
			}
		}
	}
	// A running job may advance between the two processes. For a pending
	// or in-flight receipt use only the newly checked ledger state.
	moving := child.Reused && (child.State == "pending" || child.State == "in_progress_or_unknown") && child.Operation == verified.Operation
	if (!moving && sumJSON(child) != sumJSON(verified)) || a.checkRevision(ctx, w.revision) != nil {
		return empty, tooltask.ErrChanged
	}
	return verified, nil
}
