// Package douyinpublication shares the ordinary website publication journal
// across hosts. Credentials, account checks and file staging stay with the host.
package douyinpublication

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
)

type Browser struct {
	Submit func(context.Context, string, stationbrowser.CreatorPublicationRequest, func() error) (stationbrowser.CreatorPublicationResult, error)
	Query  func(context.Context, string, string, func() error) (stationbrowser.CreatorPublicationResult, error)
	Find   func(context.Context, string, stationbrowser.CreatorPublicationQuery, func() error) (stationbrowser.CreatorPublicationResult, error)
}

type Access struct {
	Browser
	Target  apphost.ConnectionRef
	Profile string
	Check   func(context.Context, apphost.PublicationReference) func() error
	Stage   func(context.Context, apphost.PublicationRequest, Checkpoint) (string, error)
}

type Engine struct {
	Access func(context.Context) (Access, error)
	Grant  func(context.Context, apphost.ConnectionRef) (apphost.PublicationGrant, error)
}

const checkpointVersion = 1

type Checkpoint struct {
	Version        int    `json:"version"`
	TaskID         string `json:"task_id"`
	ManifestSHA256 string `json:"manifest_sha256"`
	MediaSHA256    string `json:"media_sha256"`
	Bytes          int64  `json:"bytes"`
	Submitted      bool   `json:"submitted"`
	SubmittedAt    string `json:"submitted_at,omitempty"`
	RemoteID       string `json:"remote_id,omitempty"`
	Rejected       bool   `json:"rejected,omitempty"`
	RejectionCode  int    `json:"rejection_code,omitempty"`
	ErrorCode      string `json:"error_code,omitempty"`
	BrowserStage   string `json:"browser_stage,omitempty"`
}

func (p *Engine) ContinuePublication(ctx context.Context, req apphost.PublicationRequest) (apphost.PublicationReceipt, error) {
	if req.CheckActive == nil || req.SaveCheckpoint == nil || req.OpenArtifact == nil || len(req.Draft.Artifacts) != 1 {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationInvalidDraft
	}
	if err := req.CheckActive(ctx); err != nil {
		return apphost.PublicationReceipt{}, err
	}
	a, err := p.Access(ctx)
	if err != nil {
		return apphost.PublicationReceipt{}, err
	}
	ref := a.Target
	if req.Reference.Target != ref {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationDenied
	}
	grant, err := p.Grant(ctx, ref)
	if err != nil || !grant.Allowed || grant.Version != req.GrantVersion {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationDenied
	}
	checkpoint, err := checkpointFor(req)
	if err != nil {
		return apphost.PublicationReceipt{}, err
	}
	// Submitted is an irreversible boundary. Never stage/reupload/click again;
	// only ask the creator page for the original task's result.
	if checkpoint.Submitted {
		return p.reconcile(ctx, a, req.Reference, checkpoint)
	}
	// A durable pre-submit checkpoint exposes safe resume even if materializing
	// the input or opening the creator page fails before any publish attempt.
	checkpoint.MediaSHA256, checkpoint.Bytes = req.Draft.Artifacts[0].SHA256, req.Draft.Artifacts[0].Bytes
	checkpoint.ErrorCode = ""
	if err := req.SaveCheckpoint(ctx, encodeCheckpoint(checkpoint)); err != nil {
		return apphost.PublicationReceipt{}, err
	}
	media, err := a.Stage(ctx, req, checkpoint)
	if err != nil {
		return apphost.PublicationReceipt{}, err
	}
	options, err := ParseOptions(req.Draft.Options)
	if err != nil {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationInvalidDraft
	}
	result, err := a.Submit(ctx, a.Profile, stationbrowser.CreatorPublicationRequest{
		TaskID: req.Reference.TaskID, ManifestSHA256: req.Reference.ManifestSHA256,
		Title: req.Draft.Title, Body: options.Caption(req.Draft.Body), Visibility: options.Visibility, MediaPath: media,
		Progress: func(progressCtx context.Context, stage string) error {
			checkpoint.BrowserStage = stage
			return req.SaveCheckpoint(progressCtx, encodeCheckpoint(checkpoint))
		},
		BeforeSubmit: func(checkpointCtx context.Context) error {
			if err := req.CheckActive(checkpointCtx); err != nil {
				return err
			}
			if req.BeforePost != nil {
				if err := req.BeforePost(); err != nil {
					return err
				}
			}
			checkpoint.Submitted = true
			checkpoint.SubmittedAt = time.Now().UTC().Format(time.RFC3339Nano)
			return req.SaveCheckpoint(checkpointCtx, encodeCheckpoint(checkpoint))
		},
	}, func() error { return req.CheckActive(ctx) })
	// A verified late browser outcome only updates this task's local journal.
	// It must survive request cancellation without granting another upload or
	// submit. All external actions above still use the original context.
	settleCtx, settleCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer settleCancel()
	if result.RemoteID != "" {
		checkpoint.RemoteID = result.RemoteID
		if err := req.SaveCheckpoint(settleCtx, encodeCheckpoint(checkpoint)); err != nil {
			return apphost.PublicationReceipt{}, err
		}
	}
	// A creator-center rejection is a verified terminal outcome, even though
	// the browser transport reports it as an error. Preserve the submitted
	// checkpoint so neither a restart nor a retry can upload it again.
	if result.Stage == "rejected" {
		checkpoint.Rejected, checkpoint.RejectionCode = true, result.RejectionCode
		checkpoint.ErrorCode = "creator_rejected"
		if err := req.SaveCheckpoint(settleCtx, encodeCheckpoint(checkpoint)); err != nil {
			return apphost.PublicationReceipt{}, err
		}
		return receiptFor(req.Reference, result), nil
	}
	if err != nil {
		checkpoint.ErrorCode = CreatorErrorCode(err)
		if saveErr := req.SaveCheckpoint(settleCtx, encodeCheckpoint(checkpoint)); saveErr != nil {
			return apphost.PublicationReceipt{}, saveErr
		}
		progress, _ := p.PublicationCheckpointProgress(encodeCheckpoint(checkpoint))
		return apphost.PublicationReceipt{Reference: req.Reference, State: "unknown", Progress: progress}, nil
	}
	return receiptFor(req.Reference, result), nil
}

func (p *Engine) ReconcilePublication(ctx context.Context, reference apphost.PublicationReference, raw json.RawMessage, cancel bool) (apphost.PublicationReceipt, error) {
	checkpoint, err := checkpointFrom(raw, reference)
	if err != nil {
		return apphost.PublicationReceipt{}, err
	}
	if !checkpoint.Submitted {
		state := "unknown"
		if cancel {
			state = "cancelled"
		}
		return apphost.PublicationReceipt{Reference: reference, State: state, Progress: &apphost.PublicationProgress{Stage: "uploading", ErrorCode: checkpoint.ErrorCode}}, nil
	}
	if checkpoint.Rejected {
		return apphost.PublicationReceipt{Reference: reference, State: "failed", Progress: &apphost.PublicationProgress{Stage: "rejected"}}, nil
	}
	a, err := p.Access(ctx)
	if err != nil {
		return apphost.PublicationReceipt{}, err
	}
	ref := a.Target
	if reference.Target != ref {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationDenied
	}
	return p.reconcile(ctx, a, reference, checkpoint)
}

func (p *Engine) reconcile(ctx context.Context, access Access, reference apphost.PublicationReference, checkpoint Checkpoint) (apphost.PublicationReceipt, error) {
	if checkpoint.Rejected {
		return apphost.PublicationReceipt{Reference: reference, State: "failed", Progress: &apphost.PublicationProgress{Stage: "rejected"}}, nil
	}
	// A recovered ID is durably acknowledged by apphost. It need not rewrite
	// the adapter's older checkpoint, but conflicting identities are invalid.
	if reference.RemoteID != "" {
		if checkpoint.RemoteID != "" && checkpoint.RemoteID != reference.RemoteID {
			return apphost.PublicationReceipt{}, apphost.ErrPublicationConflict
		}
		checkpoint.RemoteID = reference.RemoteID
	}
	if checkpoint.RemoteID == "" {
		return apphost.PublicationReceipt{Reference: reference, State: "unknown", Progress: &apphost.PublicationProgress{Stage: "posting", ErrorCode: checkpoint.ErrorCode}}, nil
	}
	// Reconciliation intentionally does not require the current publish grant:
	// an owner who revokes it must still be able to account for an already
	// submitted work. It does, however, re-check the exact account/profile so a
	// relogin cannot send an old receipt lookup through a different account.
	result, err := access.Query(ctx, access.Profile, checkpoint.RemoteID, access.Check(ctx, reference))
	if err != nil {
		return apphost.PublicationReceipt{Reference: reference, State: "unknown", Progress: &apphost.PublicationProgress{Stage: "posting", ErrorCode: CreatorErrorCode(err)}}, nil
	}
	result.RemoteID = checkpoint.RemoteID
	return receiptFor(reference, result), nil
}

// RecoverPublication has no artifact opener, checkpoint writer or submit
// callback. It can only identify an already submitted work in the same saved
// account, using the host's immutable draft rather than new model parameters.
func (p *Engine) RecoverPublication(ctx context.Context, req apphost.PublicationRecoveryRequest) (apphost.PublicationReceipt, error) {
	checkpoint, err := checkpointFrom(req.Checkpoint, req.Reference)
	if err != nil {
		return apphost.PublicationReceipt{}, err
	}
	if !checkpoint.Submitted || checkpoint.Rejected || checkpoint.RemoteID != "" || req.Reference.RemoteID != "" {
		return p.ReconcilePublication(ctx, req.Reference, req.Checkpoint, false)
	}
	if req.Draft.Target != req.Reference.Target || len(req.Draft.Artifacts) != 1 ||
		(checkpoint.MediaSHA256 != "" && (checkpoint.MediaSHA256 != req.Draft.Artifacts[0].SHA256 || checkpoint.Bytes != req.Draft.Artifacts[0].Bytes)) {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationConflict
	}
	options, err := ParseOptions(req.Draft.Options)
	if err != nil {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationInvalidDraft
	}
	created, err := time.Parse(time.RFC3339Nano, req.CreatedAt)
	if err != nil {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationConflict
	}
	a, err := p.Access(ctx)
	if err != nil {
		return apphost.PublicationReceipt{}, err
	}
	if err := a.Check(ctx, req.Reference)(); err != nil {
		return apphost.PublicationReceipt{}, err
	}
	if checkpoint.SubmittedAt == "" {
		// Old records cannot tell when a prepared draft actually posted.
		return apphost.PublicationReceipt{Reference: req.Reference, State: "unknown", Progress: &apphost.PublicationProgress{Stage: "posting", ErrorCode: "submission_time_unverified"}}, nil
	}
	submitted, err := time.Parse(time.RFC3339Nano, checkpoint.SubmittedAt)
	if err != nil || submitted.Before(created) || submitted.After(time.Now()) {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationConflict
	}
	if req.CheckActive == nil {
		return apphost.PublicationReceipt{}, apphost.ErrPublicationDenied
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	checkAccount := a.Check(ctx, req.Reference)
	authorize := func() error {
		if err := req.CheckActive(ctx); err != nil {
			return err
		}
		return checkAccount()
	}
	if err := authorize(); err != nil {
		return apphost.PublicationReceipt{}, err
	}
	result, err := a.Find(ctx, a.Profile, stationbrowser.CreatorPublicationQuery{
		Title: req.Draft.Title, Body: options.Caption(req.Draft.Body), Visibility: options.Visibility, CreatedAt: checkpoint.SubmittedAt,
		CreatedBefore: submitted.Add(stationbrowser.DouyinCreatorPublicationTimeout).Format(time.RFC3339Nano),
	}, authorize)
	if errors.Is(err, apphost.ErrPublicationDenied) {
		return apphost.PublicationReceipt{}, err
	}
	if err != nil {
		return apphost.PublicationReceipt{Reference: req.Reference, State: "unknown", Progress: &apphost.PublicationProgress{Stage: "posting", ErrorCode: CreatorErrorCode(err)}}, nil
	}
	if result.RemoteID != "" {
		if err := authorize(); err != nil {
			return apphost.PublicationReceipt{}, err
		}
	}
	return receiptFor(req.Reference, result), nil
}

func checkpointFor(req apphost.PublicationRequest) (Checkpoint, error) {
	if len(req.Checkpoint) == 0 {
		return Checkpoint{Version: checkpointVersion, TaskID: req.Reference.TaskID, ManifestSHA256: req.Reference.ManifestSHA256}, nil
	}
	return checkpointFrom(req.Checkpoint, req.Reference)
}

func checkpointFrom(raw json.RawMessage, reference apphost.PublicationReference) (Checkpoint, error) {
	var checkpoint Checkpoint
	if len(raw) == 0 || json.Unmarshal(raw, &checkpoint) != nil || checkpoint.Version != checkpointVersion ||
		checkpoint.TaskID != reference.TaskID || checkpoint.ManifestSHA256 != reference.ManifestSHA256 ||
		(checkpoint.MediaSHA256 != "" && !validHex(checkpoint.MediaSHA256)) || checkpoint.Bytes < 0 || strings.ContainsAny(checkpoint.RemoteID, "\x00\r\n") ||
		(checkpoint.Rejected && (!checkpoint.Submitted || checkpoint.RejectionCode == 0)) {
		return Checkpoint{}, apphost.ErrPublicationConflict
	}
	if checkpoint.SubmittedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, checkpoint.SubmittedAt); !checkpoint.Submitted || err != nil {
			return Checkpoint{}, apphost.ErrPublicationConflict
		}
	}
	return checkpoint, nil
}

type Options struct {
	Visibility string   `json:"visibility"`
	Tags       []string `json:"tags,omitempty"`
}

func ParseOptions(raw json.RawMessage) (Options, error) {
	var value Options
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if len(raw) > 64<<10 || dec.Decode(&value) != nil || dec.Decode(new(any)) != io.EOF || (value.Visibility != "public" && value.Visibility != "private" && value.Visibility != "friends") {
		return value, errors.New("visibility invalid")
	}
	for i, tag := range value.Tags {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "#")
		if tag == "" || strings.ContainsAny(tag, " #\t\r\n,，") {
			return value, errors.New("tag invalid")
		}
		value.Tags[i] = tag
	}
	return value, nil
}

func (o Options) Caption(body string) string {
	if len(o.Tags) == 0 {
		return body
	}
	return strings.TrimSpace(body + "\n#" + strings.Join(o.Tags, " #"))
}

func receiptFor(reference apphost.PublicationReference, result stationbrowser.CreatorPublicationResult) apphost.PublicationReceipt {
	if result.RemoteID != "" {
		reference.RemoteID = result.RemoteID
	}
	if result.Stage == "rejected" {
		// A verified platform rejection is terminal even when it does not expose
		// a work ID. The durable submitted checkpoint still prevents re-upload.
		return apphost.PublicationReceipt{Reference: reference, State: "failed", Progress: &apphost.PublicationProgress{Stage: "rejected"}}
	}
	if result.Published && reference.RemoteID != "" {
		return apphost.PublicationReceipt{Reference: reference, State: "published"}
	}
	if result.Submitted && reference.RemoteID != "" {
		return apphost.PublicationReceipt{Reference: reference, State: "accepted"}
	}
	return apphost.PublicationReceipt{Reference: reference, State: "unknown"}
}

func encodeCheckpoint(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }

func (p *Engine) PublicationCheckpointProgress(raw json.RawMessage) (*apphost.PublicationProgress, error) {
	var checkpoint Checkpoint
	if json.Unmarshal(raw, &checkpoint) != nil || checkpoint.Version != checkpointVersion {
		return nil, apphost.ErrPublicationConflict
	}
	stage := "uploading"
	if checkpoint.BrowserStage != "" {
		stage = checkpoint.BrowserStage
	}
	if checkpoint.Submitted {
		stage = "posting"
	}
	if checkpoint.RemoteID != "" {
		stage = "accepted"
	}
	if checkpoint.Rejected {
		stage = "rejected"
	}
	return &apphost.PublicationProgress{Stage: stage, ErrorCode: checkpoint.ErrorCode}, nil
}

// Only host-defined codes reach the model/UI. Raw browser failures, response
// bodies and private profile paths are never copied into task diagnostics.
func CreatorErrorCode(err error) string {
	switch {
	case errors.Is(err, stationbrowser.ErrDouyinWebLoginRequired):
		return "creator_login_required"
	case errors.Is(err, stationbrowser.ErrDouyinLoginActive):
		return "creator_profile_busy"
	case errors.Is(err, stationbrowser.ErrCreatorPublicationControls):
		return "creator_controls_unavailable"
	case errors.Is(err, stationbrowser.ErrCreatorPublicationUpload):
		return "creator_upload_incomplete"
	case errors.Is(err, stationbrowser.ErrCreatorPublicationVisibility):
		return "creator_visibility_unconfirmed"
	case errors.Is(err, stationbrowser.ErrCreatorPublicationCaption):
		return "creator_caption_unconfirmed"
	case errors.Is(err, stationbrowser.ErrCreatorPublicationUnknown):
		return "creator_result_unknown"
	case errors.Is(err, stationbrowser.ErrBrowserUnavailable):
		return "creator_browser_unavailable"
	case errors.Is(err, context.Canceled):
		return "creator_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "creator_timeout"
	default:
		return "creator_failed"
	}
}

func validHex(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
