package apphost

import (
	"context"
	"encoding/json"
	"errors"
	"maps"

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

var ErrPublicationIdentity = errors.New("请先在原工作台同步本人作品以核对投稿账号，账号变化时请重新登录")
var ErrPublicationHistory = errors.New("本机投稿记录正在使用、已变化或无法读取，请核对原任务并重新打开审核")
var ErrPublicationRepeat = errors.New("该成片有投稿记录，请先核对平台记录，再由主人确认是否再次投稿")

func (p *Publisher) WithPublicationHistory(app string, lock PublicationLocker) *Publisher {
	cp := *p
	cp.historyLocks = maps.Clone(p.historyLocks)
	if cp.historyLocks == nil {
		cp.historyLocks = make(map[string]PublicationLocker)
	}
	cp.historyLocks[app] = lock
	return &cp
}
func (p *Publisher) lockMedia(target ConnectionRef, files []PublicationArtifact) (PublicationLease, error) {
	lock := p.historyLocks[target.AppID]
	if lock == nil {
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
	if errors.Is(err, ErrPublicationIdentity) {
		return nil, ErrPublicationIdentity
	}
	if err != nil || identity == "" {
		return nil, ErrPublicationHistory
	}
	lease, err := lock(identity, files[0].SHA256)
	if err != nil || lease == nil {
		return nil, ErrPublicationHistory
	}
	return lease, nil
}

// Only the attempt that wrote an uncertain marker may promote it after a
// later lookup. A newer resubmission must keep its own result and version.
func (p *Publisher) promoteHistory(ctx context.Context, job pluginhost.Job, record publicationRecord) {
	if p.historyLocks[record.Draft.Target.AppID] == nil {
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
	return p.shareHistory(ctx, actor, app, nil)
}

// ShareConnectionHistory never attributes a different login's task to the active creator.
func (p *Publisher) ShareConnectionHistory(ctx context.Context, actor pluginhost.Invocation, target ConnectionRef) (int, error) {
	return p.shareHistory(ctx, actor, target.AppID, &target)
}
func (p *Publisher) shareHistory(ctx context.Context, actor pluginhost.Invocation, app string, target *ConnectionRef) (int, error) {
	if p.historyLocks[app] == nil || p.allowApp != nil && !p.allowApp(app) {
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
				if r.Draft.Target.AppID != app || !p.allowed(r.Draft) || target != nil && r.Draft.Target != *target {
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
