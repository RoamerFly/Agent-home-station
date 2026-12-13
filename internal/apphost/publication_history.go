package apphost

import (
	"context"
	"encoding/json"
	"errors"

	"wechat-bot/internal/pluginhost"
)

// PublicationMatch is limited to the owner review. No other installation's
// grant, task ID, title, file path or remote receipt is needed.
type PublicationMatch struct {
	Version  string `json:"version"`
	Accepted bool   `json:"accepted"`
}
type PublicationLease interface {
	Match() PublicationMatch
	Record(accepted bool) error
	Close()
}
type PublicationLocker func(identity, digest string) (PublicationLease, error)
type PublicationIdentityProvider interface {
	PublicationIdentity(ConnectionRef) (string, error)
}

var ErrPublicationHistory = errors.New("本机投稿记录正在使用、已变化或无法读取，请核对原任务并重新打开审核")
var ErrPublicationRepeat = errors.New("该成片有投稿记录，请先核对平台记录，再由主人确认是否再次投稿")

func (p *Publisher) WithPublicationHistory(app string, lock PublicationLocker) *Publisher {
	cp := *p
	cp.historyApp, cp.historyLock = app, lock
	return &cp
}
func (p *Publisher) lockMedia(target ConnectionRef, files []PublicationArtifact) (PublicationLease, error) {
	if p.historyLock == nil || target.AppID != p.historyApp {
		return nil, nil
	}
	if len(files) != 1 {
		return nil, ErrPublicationInvalidDraft
	}
	entry, ok := p.registry.Lookup(target.AppID)
	if !ok {
		return nil, ErrPublicationUnavailable
	}
	provider, ok := entry.Provider.(PublicationIdentityProvider)
	if !ok {
		return nil, ErrPublicationUnavailable
	}
	identity, err := provider.PublicationIdentity(target)
	if err != nil || identity == "" {
		return nil, ErrPublicationHistory
	}
	lease, err := p.historyLock(identity, files[0].SHA256)
	if err != nil || lease == nil {
		return nil, ErrPublicationHistory
	}
	return lease, nil
}

// Only the attempt that wrote an uncertain marker may promote it after a
// later lookup. A newer resubmission must keep its own result and version.
func (p *Publisher) promoteHistory(ctx context.Context, job pluginhost.Job, record publicationRecord) {
	if p.historyLock == nil || p.historyApp != record.Draft.Target.AppID {
		return
	}
	state, e := p.publicationCheckpoint(ctx, job, record)
	var submitted PublicationMatch
	if e != nil || json.Unmarshal(state.Records["history"], &submitted) != nil || submitted.Version == "" || submitted.Accepted {
		return
	}
	lease, e := p.lockMedia(record.Draft.Target, record.Draft.Artifacts)
	if e != nil || lease == nil {
		return
	}
	defer lease.Close()
	if lease.Match() == submitted {
		_ = lease.Record(true)
	}
}

// Include both targeted drafts and local creator drafts approved later.
// Never treat an interrupted upload, an unapproved draft, or a cancelled
// pre-post task as evidence of a platform submission.
func (p *Publisher) SharePublicationHistory(ctx context.Context, actor pluginhost.Invocation, app string) (int, error) {
	if p.historyLock == nil || app != p.historyApp || p.allowApp != nil && !p.allowApp(app) {
		return 0, ErrPublicationUnavailable
	}
	n := 0
	for _, plugin := range []string{"application/local", "application/" + app} {
		var after int64
		for {
			page, e := p.store.JobsForTool(ctx, plugin, "publication", after, 100)
			if e != nil {
				return n, ErrPublicationHistory
			}
			for _, job := range page.Items {
				if !sameActor(actor, job.Context) || job.State == "pending" {
					continue
				}
				r, e := publicationFromJob(job)
				if e != nil {
					return n, ErrPublicationHistory
				}
				if r.Draft.Target.AppID != app || !p.allowed(r.Draft) {
					continue
				}
				accepted := job.RemoteID != "" || job.State == "completed" || job.State == "running"
				if !accepted {
					progress, e := p.listProgress(ctx, job, r)
					if e != nil {
						return n, ErrPublicationHistory
					}
					if progress == nil || (progress.Stage != "posting" && progress.Stage != "accepted") {
						continue
					}
					accepted = progress.Stage == "accepted"
				}
				lease, e := p.lockMedia(r.Draft.Target, r.Draft.Artifacts)
				if e != nil {
					return n, e
				}
				if lease.Match().Version == "" {
					e = lease.Record(accepted)
					if e == nil {
						n++
					}
				}
				lease.Close()
				if e != nil {
					return n, ErrPublicationHistory
				}
			}
			if !page.HasMore {
				break
			}
			after = page.Next
		}
	}
	return n, nil
}
