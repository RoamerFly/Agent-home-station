// Package tooltask binds versioned component requests to an authenticated
// caller and a durable job. It does not convey filesystem or model authority.
package tooltask

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"time"

	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/strictjson"
)

const Protocol = 1

type Request struct {
	Protocol   int             `json:"protocol"`
	TaskID     string          `json:"task_id"`
	Caller     string          `json:"caller"`
	Tool       string          `json:"tool"`
	Action     string          `json:"action"`
	Operation  string          `json:"operation,omitempty"`
	Resources  []string        `json:"resources,omitempty"`
	Parameters json.RawMessage `json:"parameters,omitempty"`
}

type Progress struct {
	Unit      string `json:"unit"`
	Start     int64  `json:"start"`
	Processed int64  `json:"processed"`
	Total     int64  `json:"total"`
}

type Artifact struct {
	Ref    string `json:"ref"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// ManifestEntry describes a verified item affected by a directory change.
// Paths are relative to the requested directory, never local absolute paths.
type ManifestEntry struct {
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Version   string `json:"version"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256,omitempty"`
}

// MoveStatus is reported only for a verified cross-volume destination.
// Progress counts the source entries whose removal was confirmed.
type MoveStatus struct {
	TargetVerified bool   `json:"target_verified"`
	SourceState    string `json:"source_state"`
	Remaining      int    `json:"remaining_entries"`
	Proof          string `json:"source_proof,omitempty"`
}

type ProcessResult struct {
	ExitCode int `json:"exit_code"`
}

type Outcome struct {
	CleanupPending bool            `json:"cleanup_pending,omitempty"`
	Process        *ProcessResult  `json:"process,omitempty"`
	Move           *MoveStatus     `json:"move,omitempty"`
	Manifest       []ManifestEntry `json:"manifest,omitempty"`
	Progress       Progress        `json:"progress"`
	Artifacts      []Artifact      `json:"artifacts,omitempty"`
	Continuation   json.RawMessage `json:"continuation,omitempty"`
	ErrorCode      string          `json:"error_code,omitempty"`
}

type Receipt struct {
	Protocol        int             `json:"protocol"`
	TaskID          string          `json:"task_id"`
	Caller          string          `json:"caller"`
	Tool            string          `json:"tool"`
	Operation       string          `json:"operation,omitempty"`
	State           string          `json:"state"`
	Reused          bool            `json:"reused"`
	CancelRequested bool            `json:"cancel_requested"`
	Effective       json.RawMessage `json:"effective_parameters,omitempty"`
	Outcome
}

// Plan and Execution are supplied by trusted in-process code. The resolver
// must reject unrecognized resources/parameters before anything is persisted.
// Check re-evaluates the live binding before replay and at every checkpoint.
type Plan struct {
	Authorization string
	Effective     json.RawMessage
	Check         func() bool
	Execute       func(context.Context, func(Progress) error) Outcome
}

type Service struct {
	Store                                         *pluginhost.Store
	Caller, Tool, Version, Digest, ConfigRevision string
	Resolve                                       func(Request) (Plan, error)
}

var (
	ErrInvalid   = errors.New("invalid_request")
	ErrDenied    = errors.New("access_denied")
	ErrChanged   = errors.New("resource_changed")
	ErrCancelled = errors.New("cancelled")
	token        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

func Decode(raw []byte, to any) error {
	if _, err := taskJSON(raw); err != nil || strictjson.DecodeKnownFields(raw, to) != nil {
		return ErrInvalid
	}
	return nil
}

// encoding/json also matches struct fields case-insensitively. A caller
// cannot specify two spellings and leave the resolved action to field order.
func taskJSON(raw json.RawMessage) (any, error) {
	v, err := strictjson.Decode(raw)
	if err != nil || !uniqueFields(v) {
		return nil, ErrInvalid
	}
	return v, nil
}

func uniqueFields(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		seen := make(map[string]bool, len(v))
		for k, child := range v {
			fold := strings.ToUpper(k)
			if seen[fold] || !uniqueFields(child) {
				return false
			}
			seen[fold] = true
		}
	case []any:
		for _, child := range v {
			if !uniqueFields(child) {
				return false
			}
		}
	}
	return true
}

func object(raw json.RawMessage) bool {
	value, err := taskJSON(raw)
	_, ok := value.(map[string]any)
	return err == nil && ok
}

// Keep exact JSON numbers, including byte offsets above 2^53. Persisted
// requests may have their object keys reordered by the ledger.
func sameParameters(before, now json.RawMessage) bool {
	if bytes.Equal(before, now) {
		return true
	}
	a, err := taskJSON(before)
	if err != nil {
		return false
	}
	b, err := taskJSON(now)
	return err == nil && reflect.DeepEqual(a, b)
}

func (s Service) owns(j pluginhost.Job, req Request) bool {
	c := j.Context
	return j.Version == s.Version && j.PackageDigest == s.Digest && j.ConfigRevision == s.ConfigRevision &&
		c.Account == s.Store.Account() && c.Thread == s.Caller && c.Requester == s.Caller && c.RequestKey == req.TaskID &&
		c.Purpose == req.Operation && j.Tool == req.Operation
}

func rejection(req Request, err error) Receipt {
	code := "ledger_error"
	switch {
	case errors.Is(err, pluginhost.ErrRequestConflict):
		code = "task_conflict"
	case errors.Is(err, sql.ErrNoRows):
		code = "task_not_found"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		code = "interrupted"
	case errors.Is(err, ErrInvalid):
		code = ErrInvalid.Error()
	case errors.Is(err, ErrChanged):
		code = ErrChanged.Error()
	case errors.Is(err, ErrDenied):
		code = ErrDenied.Error()
	}
	r := Receipt{Protocol: Protocol, State: "rejected", Outcome: Outcome{ErrorCode: code}}
	if token.MatchString(req.TaskID) {
		r.TaskID = req.TaskID
	}
	return r
}

// Run is the single entry for direct calls, status requests and cancellation.
// A matching retry reads the checkpoint, it never resubmits an uncertain job.
func (s Service) Run(ctx context.Context, req Request) Receipt {
	reply, err := s.run(ctx, req)
	if err != nil {
		reply = rejection(req, err)
	}
	reply.Caller, reply.Tool = s.Caller, s.Tool
	return reply
}

func (s Service) run(ctx context.Context, req Request) (Receipt, error) {
	var empty Receipt
	if s.Store == nil || s.Resolve == nil || req.Protocol != Protocol || !token.MatchString(req.TaskID) ||
		!token.MatchString(s.Caller) || req.Tool != s.Tool || req.Caller != s.Caller {
		return empty, ErrInvalid
	}
	action := req.Action
	var j pluginhost.Job
	var err error
	if action == "status" || action == "cancel" {
		if req.Operation != "" || req.Resources != nil || req.Parameters != nil {
			return empty, ErrInvalid
		}
		j, err = s.Store.ComponentJob(ctx, s.Tool, s.Caller, req.TaskID)
		if err != nil {
			return empty, err
		}
		var original Request
		if Decode(j.Arguments, &original) != nil || original.TaskID != req.TaskID || original.Caller != s.Caller ||
			original.Tool != s.Tool || original.Protocol != Protocol || original.Action != "submit" {
			return empty, ErrDenied
		}
		// Do not even resolve the old file references under a new program.
		if !s.owns(j, original) {
			return empty, ErrChanged
		}
		req = original
	} else if action != "submit" {
		return empty, ErrInvalid
	}
	if !token.MatchString(req.Operation) || !object(req.Parameters) {
		return empty, ErrInvalid
	}
	seen := map[string]bool{}
	for _, key := range req.Resources {
		if !token.MatchString(key) || seen[key] {
			return empty, ErrInvalid
		}
		seen[key] = true
	}
	plan, err := s.Resolve(req)
	if err != nil {
		return empty, err
	}
	if plan.Authorization == "" || plan.Check == nil || !plan.Check() || plan.Execute == nil || !object(plan.Effective) {
		return empty, ErrDenied
	}
	reused := true
	if action == "submit" {
		raw, err := json.Marshal(req)
		if err != nil {
			return empty, ErrInvalid
		}
		intent := pluginhost.Job{
			Version: s.Version, PackageDigest: s.Digest, ConfigRevision: s.ConfigRevision, Tool: req.Operation,
			Context:   pluginhost.Invocation{Account: s.Store.Account(), Thread: s.Caller, Requester: s.Caller, Purpose: req.Operation, RequestKey: req.TaskID, Authorization: plan.Authorization},
			Arguments: raw,
		}
		var created bool
		j, created, err = s.Store.CreateComponentJob(ctx, s.Tool, intent)
		if err != nil {
			return empty, err
		}
		reused = !created
	}
	current := func(job pluginhost.Job) bool {
		return s.owns(job, req) && job.Context.Authorization == plan.Authorization &&
			(len(job.Submission) == 0 || sameParameters(job.Submission, plan.Effective))
	}
	if !current(j) || !plan.Check() {
		return empty, ErrChanged
	}
	if action == "cancel" {
		for j.Recovery() != "terminal" && !j.CancelRequested {
			if !current(j) || !plan.Check() {
				return empty, ErrDenied
			}
			updated, err := s.Store.RequestJobCancel(ctx, j.ID, j.Revision)
			if errors.Is(err, pluginhost.ErrRevision) {
				j, err = s.Store.Job(ctx, j.ID)
				if err != nil {
					return empty, err
				}
				continue
			}
			if err != nil {
				return empty, err
			}
			j = updated
		}
	}
	if j.State == "pending" && action == "submit" {
		claimed, err := s.Store.ClaimJobWithSubmission(ctx, j.ID, j.Revision, plan.Effective)
		if errors.Is(err, pluginhost.ErrRevision) {
			j, err = s.Store.Job(ctx, j.ID)
			reused = true
		} else if err == nil {
			// The caller that wins the claim performs the work, even if
			// another process created the pending intent.
			reused = false
			j, err = s.execute(ctx, claimed, plan)
		}
		if err != nil {
			return empty, err
		}
	}
	if !current(j) || !plan.Check() {
		return empty, ErrDenied
	}
	return receipt(j, reused)
}

func receipt(j pluginhost.Job, reused bool) (Receipt, error) {
	r := Receipt{Protocol: Protocol, TaskID: j.Context.RequestKey, Operation: j.Tool, State: j.State,
		Effective: j.Submission, CancelRequested: j.CancelRequested, Reused: reused}
	if len(j.Result) > 0 && Decode(j.Result, &r.Outcome) != nil {
		return Receipt{}, ErrInvalid
	}
	switch j.State {
	case "submitting":
		r.State = "in_progress_or_unknown"
	case "completed":
		if len(r.Continuation) > 0 {
			r.State = "partial"
		}
	case "cancelled":
		r.ErrorCode = "cancelled"
	case "needs_review":
		r.ErrorCode = "outcome_unknown"
	}
	return r, nil
}

func (p Progress) validAfter(old Progress) bool {
	return token.MatchString(p.Unit) && p.Start >= 0 && p.Processed >= old.Processed && p.Processed <= p.Total &&
		(old.Unit == "" || old.Unit == p.Unit && old.Start == p.Start && old.Total == p.Total)
}

func (o Outcome) validAfter(old Progress) bool {
	if !o.Progress.validAfter(old) || o.ErrorCode != "" && !token.MatchString(o.ErrorCode) {
		return false
	}
	if len(o.Continuation) > 0 && !object(o.Continuation) {
		return false
	}
	if o.ErrorCode == "" && o.Progress.Processed < o.Progress.Total && len(o.Continuation) == 0 {
		return false
	}
	for _, a := range o.Artifacts {
		sum, err := hex.DecodeString(a.SHA256)
		if err != nil || len(sum) != sha256.Size || !token.MatchString(a.Ref) || a.Bytes < 0 {
			return false
		}
	}
	return true
}

func (s Service) execute(ctx context.Context, j pluginhost.Job, plan Plan) (pluginhost.Job, error) {
	var last Progress
	checkpoint := func(p Progress) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !plan.Check() {
			return ErrDenied
		}
		if !p.validAfter(last) {
			return ErrInvalid
		}
		current, err := s.Store.Job(ctx, j.ID)
		if err != nil {
			return err
		}
		if current.CancelRequested {
			return ErrCancelled
		}
		raw, _ := json.Marshal(Outcome{Progress: p})
		_, err = s.Store.CheckpointComponent(ctx, j.ID, current.Revision, raw, false)
		if errors.Is(err, pluginhost.ErrRevision) {
			latest, readErr := s.Store.Job(ctx, j.ID)
			if readErr == nil && latest.CancelRequested {
				return ErrCancelled
			}
		}
		if err == nil {
			last = p
		}
		return err
	}
	var result Outcome
	if ctx.Err() == nil && plan.Check() {
		result = plan.Execute(ctx, checkpoint)
	}
	durable, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		current, err := s.Store.Job(durable, j.ID)
		if err != nil {
			return j, err
		}
		raw, marshalErr := json.Marshal(result)
		var next pluginhost.Job
		switch {
		case !plan.Check():
			next, err = s.Store.ReviewJobFailure(durable, j.ID, current.Revision, pluginhost.JobFailureAuthority)
		case marshalErr != nil || !result.validAfter(last):
			next, err = s.Store.ReviewJobFailure(durable, j.ID, current.Revision, pluginhost.JobFailureValidation)
		case result.ErrorCode == "recovery_required":
			// An ambiguous local publication is not a confirmed failure.
			next, err = s.Store.ReviewJobFailure(durable, j.ID, current.Revision, pluginhost.JobFailureResultMode)
		case result.ErrorCode == "cancelled":
			next, err = s.Store.CheckpointComponent(durable, j.ID, current.Revision, raw, true)
		case result.ErrorCode != "":
			next, err = s.Store.FailJob(durable, j.ID, current.Revision, raw)
		default:
			next, err = s.Store.CompleteJob(durable, j.ID, current.Revision, nil, raw)
		}
		if !errors.Is(err, pluginhost.ErrRevision) {
			return next, err
		}
	}
}
