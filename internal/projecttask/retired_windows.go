package projecttask

import (
	"context"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/tooltask"
)

// RetiredSource is supplied only by the station from its private checkpoint.
// Never accept a directory, transfer identifier or binary from the client.
type RetiredSource struct {
	TaskID, Binary, DirectoryVersion, Scope string
	Operations                              []string
}

type RetiredTask struct {
	Permanent bool                     `json:"permanent,omitempty"`
	Confirmed []tooltask.ManifestEntry `json:"confirmed,omitempty"`
	Directory *treeSpec                `json:"directory,omitempty"`
	Source    string                   `json:"source,omitempty"`
	Operation string                   `json:"operation"`
	Path      string                   `json:"path"`
	State     string                   `json:"state"`
	Progress  tooltask.Progress        `json:"progress"`
	Segmented bool                     `json:"segmented"`
	Cleanup   *CleanupPreview          `json:"cleanup,omitempty"`
}

func (a Access) retired() bool {
	return a.Session != "" && a.withRegistry(false, func(_ string, r registry) error {
		if len(r.Roots) != 0 {
			return tooltask.ErrDenied
		}
		return nil
	}) == nil
}

// ReviewRetired reads only the private ledger. In particular it never resolves
// an old project path, runs the old executable or calls Service.Run.
func (a Access) ReviewRetired(ctx context.Context, src RetiredSource, confirmation string, check func(operation, key string, committing bool) bool) (RetiredTask, error) {
	var empty RetiredTask
	if !idPattern.MatchString(src.TaskID) || src.Binary == "" || src.Scope == "" || check == nil || !a.retired() {
		return empty, tooltask.ErrDenied
	}
	svc, err := a.changeService(src.Binary, workspace{}, nil)
	if err != nil {
		return empty, err
	}
	defer svc.Store.Close()
	job, err := svc.Store.ComponentJob(ctx, ID, a.Caller, src.TaskID)
	var req tooltask.Request
	var p changeSpec
	if err != nil || job.Version != svc.Version || job.PackageDigest != src.Binary || job.ConfigRevision != svc.ConfigRevision ||
		job.Context.Account != svc.Store.Account() || job.Context.Requester != a.Caller || job.Context.Thread != a.Caller ||
		job.Context.RequestKey != src.TaskID || job.Context.Purpose != job.Tool ||
		tooltask.Decode(job.Arguments, &req) != nil || req.Protocol != tooltask.Protocol || req.Caller != a.Caller || req.Tool != ID || req.TaskID != src.TaskID ||
		!stationSavedChange(req) || req.Operation != job.Tool || req.Resources[0] != "projects" {
		return empty, tooltask.ErrDenied
	}
	// Rebuild the original directory version from the recorded scope and
	// ordered rights. This uses no current path or replacement delegation.
	page, err := agenthost.PageDirectories(job.Context.Authorization, []agenthost.Directory{{ID: "projects", Path: ".", Source: "owner_selection", Operations: src.Operations}}, agenthost.DirectoryQuery{})
	if err != nil || page.Version != src.DirectoryVersion {
		return empty, tooltask.ErrDenied
	}
	var key string
	if req.Operation == ProcessRun {
		var spec processSpec
		if tooltask.Decode(req.Parameters, &spec) != nil || !validChangePath(spec.Source) || !validChangePath(spec.Program) {
			return empty, tooltask.ErrDenied
		}
		key = stationProcessKey(req, spec)
		p.Path = spec.Source + "/" + spec.Program
	} else {
		if tooltask.Decode(req.Parameters, &p) != nil || !validChangePath(p.Path) {
			return empty, tooltask.ErrDenied
		}
		key = stationChangeKey(req, p)
	}
	if !check(req.Operation, key, false) {
		return empty, tooltask.ErrDenied
	}
	var out tooltask.Outcome
	if len(job.Result) > 0 && tooltask.Decode(job.Result, &out) != nil {
		return empty, tooltask.ErrChanged
	}
	transfer := p.transferSpec()
	view := RetiredTask{Source: p.Source, Directory: p.Directory, Operation: req.Operation, Path: p.Path, State: job.State, Progress: out.Progress, Segmented: transfer != nil}
	if job.Recovery() != "terminal" {
		view.State = "in_progress_or_unknown"
	} else if job.State == "completed" && len(out.Continuation) > 0 {
		view.State = "partial"
	}
	if p.Permanent {
		if confirmation != "" {
			return empty, tooltask.ErrDenied
		}
		report, e := a.InspectPermanent(ctx, src.TaskID)
		if e != nil || report.Root != "projects" || report.Path != p.Path || report.Progress != view.Progress {
			return empty, tooltask.ErrChanged
		}
		view.Permanent, view.Confirmed, view.State = true, report.Confirmed, report.State
		return view, nil
	}
	if transfer == nil || transfer.Offset != 0 || transfer.Abort || transfer.Probe || job.Recovery() != "terminal" {
		if confirmation != "" {
			return empty, tooltask.ErrDenied
		}
		return view, nil
	}
	// A later chunk cannot authorize cleanup of another request's payload.
	review, err := a.cleanupUpload(ctx, transfer.ID, confirmation, &cleanupGuard{first: job.ID, scope: src.Scope, check: func() bool {
		return check(req.Operation, key, true) && a.retired()
	}})
	if err == nil {
		view.Cleanup = &review
	} else if confirmation != "" || ctx.Err() != nil {
		return empty, err
	}
	return view, nil
}
