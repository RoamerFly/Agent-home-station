package apphost

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"wechat-bot/internal/pluginhost"
)

// PublicationApproval is supplied only by the owner session after previewing
// the immutable media. Title and options are persisted before submission.
type PublicationApproval struct {
	Repeat       string          `json:"repeat_version,omitempty"`
	AppID        string          `json:"app_id"`
	JobID        string          `json:"job_id"`
	Revision     int             `json:"revision"`
	Manifest     string          `json:"manifest_sha256"`
	ConnectionID string          `json:"connection_id"`
	Title        string          `json:"title"`
	Body         string          `json:"body"`
	Options      json.RawMessage `json:"platform_options"`
}

// ReviseLocalDraft updates one unsubmitted, owner-reviewed creator draft.
// It does not select a connection, grant approval or create a second job.
func (p *Publisher) ReviseLocalDraft(ctx context.Context, actor pluginhost.Invocation, edit PublicationApproval, media PublicationArtifact) (PublicationView, error) {
	if p == nil || p.store == nil || p.validate == nil || !p.requireReview {
		return PublicationView{}, ErrPublicationUnavailable
	}
	job, err := p.store.Job(ctx, edit.JobID)
	if err != nil {
		return PublicationView{}, ErrNotFound
	}
	r, err := publicationFromJob(job)
	if err != nil || job.State != "pending" || job.CancelRequested || job.Revision != edit.Revision || r.Manifest != edit.Manifest || r.Approval != "" {
		return PublicationView{}, ErrPublicationConflict
	}
	d := r.Draft
	if !sameActor(actor, job.Context) || !p.allowed(d) || !isLocal(d.Target) || d.CreatorApp == "" || d.CreatorApp != edit.AppID || edit.ConnectionID != "" || edit.Repeat != "" {
		return PublicationView{}, ErrPublicationDenied
	}
	if len(d.Artifacts) != 1 || d.Project != nil {
		return PublicationView{}, ErrPublicationInvalidDraft
	}
	d.Title, d.Body, d.Options = strings.TrimSpace(edit.Title), strings.TrimSpace(edit.Body), edit.Options
	d.Artifacts = []PublicationArtifact{media}
	if d.Title == "" || !validDraft(d) || p.validate(ctx, job, d) != nil {
		return PublicationView{}, ErrPublicationInvalidDraft
	}
	r.Draft = d
	r.Manifest = publicationManifest(d)
	job.Arguments, err = json.Marshal(r)
	if err != nil {
		return PublicationView{}, ErrPublicationInvalidDraft
	}
	// The store only replaces arguments while the exact revision is pending.
	// Approval remains empty and the target remains local.
	job, err = p.store.ApprovePublicationDraft(ctx, job)
	if errors.Is(err, pluginhost.ErrRevision) {
		return PublicationView{}, ErrPublicationConflict
	}
	if err != nil {
		return PublicationView{}, err
	}
	return viewFor(job, r), nil
}

func (p *Publisher) ApproveAndSubmit(ctx context.Context, actor pluginhost.Invocation, review PublicationApproval) (PublicationView, error) {
	if p.managementOnly {
		return PublicationView{}, ErrSubmissionPaused
	}
	if p == nil || p.store == nil {
		return PublicationView{}, ErrPublicationUnavailable
	}
	job, err := p.store.Job(ctx, review.JobID)
	if err != nil {
		return PublicationView{}, ErrNotFound
	}
	record, err := publicationFromJob(job)
	if err != nil {
		return PublicationView{}, err
	}
	if !sameActor(actor, job.Context) {
		return PublicationView{}, ErrPublicationOwnership
	}
	draft := record.Draft
	if !p.allowed(draft) || draft.CreatorApp != review.AppID && draft.Target.AppID != review.AppID {
		return PublicationView{}, ErrNotFound
	}
	if job.Revision != review.Revision || record.Manifest != review.Manifest || job.State != "pending" || job.CancelRequested {
		return PublicationView{}, ErrPublicationConflict
	}
	target, err := p.ResolveTarget(ctx, review.AppID, review.ConnectionID)
	if err != nil {
		return PublicationView{}, err
	}
	if !isLocal(draft.Target) && draft.Target != target {
		return PublicationView{}, ErrPublicationDenied
	}
	draft.Target, draft.Title, draft.Body, draft.Options = target, strings.TrimSpace(review.Title), strings.TrimSpace(review.Body), review.Options
	if !validDraft(draft) || draft.Title == "" {
		return PublicationView{}, ErrPublicationInvalidDraft
	}
	_, version, digest, registration, err := p.draftContract(ctx, target)
	if err != nil {
		return PublicationView{}, err
	}
	if registration == "unauthorised" {
		return PublicationView{}, ErrPublicationDenied
	}
	entry, _ := p.registry.Lookup(target.AppID)
	if workflow, ok := entry.Provider.(CheckpointedPublicationProvider); ok {
		if err := workflow.ValidatePublicationDraft(draft); err != nil {
			return PublicationView{}, ErrPublicationInvalidDraft
		}
	}
	if p.validate != nil && p.validate(ctx, job, draft) != nil {
		return PublicationView{}, ErrPublicationInvalidDraft
	}
	manifest := publicationManifest(draft)
	lease, err := p.lockMedia(target, draft.Artifacts)
	if err != nil {
		return PublicationView{}, err
	}
	if lease != nil {
		defer lease.Close()
		if lease.Match().Version != review.Repeat {
			return PublicationView{}, ErrPublicationRepeat
		}
		cp := *p
		cp.held = lease
		p = &cp
	} else if review.Repeat != "" {
		return PublicationView{}, ErrPublicationConflict
	}
	record = publicationRecord{Draft: draft, Manifest: manifest, Approval: manifest, Prior: review.Repeat}
	job.Arguments, err = json.Marshal(record)
	if err != nil {
		return PublicationView{}, err
	}
	job.Version, job.PackageDigest, job.ConfigRevision = version, digest, registration
	job, err = p.store.ApprovePublicationDraft(ctx, job)
	if errors.Is(err, pluginhost.ErrRevision) {
		return PublicationView{}, ErrPublicationConflict
	}
	if err != nil {
		return PublicationView{}, err
	}
	return p.submit(ctx, job, record)
}
