package station

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/pluginhost"
)

// The origin is issued from the local chat event. It is not accepted in tool
// arguments or HTTP payloads, and survives a model or station restart.
type localPublicationOrigin struct {
	CreatorDraft bool                          `json:"creator_draft,omitempty"`
	Request      string                        `json:"request_id"`
	Source       *companion.SourceRef          `json:"source"`
	Observations []localPublicationObservation `json:"observations,omitempty"`
	Notices      []localPublicationNotice      `json:"notices,omitempty"`
}

type localPublicationNotice struct {
	AppID        string `json:"app_id"`
	GrantVersion string `json:"grant_version"`
}

func localNoticeGrantVersion(fish, owner string, record localDouyinWebRecord) string {
	return localCheckpointKey("douyin-notice-grant-v1", fish, owner, record)
}

func (t *localToolSet) publicationOrigin(source *companion.SourceRef) localPublicationOrigin {
	origin := localPublicationOrigin{Request: t.traceID, Source: source}
	for _, read := range t.appReads {
		ref := localPublicationObservation{ConnectionRef: read.ConnectionRef, ContentID: read.ContentID, Field: read.Field, GrantVersion: read.GrantVersion}
		if !slices.Contains(origin.Observations, ref) {
			origin.Observations = append(origin.Observations, ref)
		}
	}
	for _, proof := range t.noticeReads {
		ref := localPublicationNotice{AppID: "douyin", GrantVersion: localNoticeGrantVersion(t.access.fishID, t.access.ownerID, proof.record)}
		if !slices.Contains(origin.Notices, ref) {
			origin.Notices = append(origin.Notices, ref)
		}
	}
	return origin
}

type localPublicationObservation struct {
	apphost.ConnectionRef
	ContentID    string                   `json:"content_id"`
	Field        apphost.ObservationField `json:"field"`
	GrantVersion string                   `json:"grant_version"`
}

func localPublicationArtifact(a localArtifact) apphost.PublicationArtifact {
	return apphost.PublicationArtifact{ID: a.ID, SHA256: a.SHA256, Name: a.Name, Bytes: a.Bytes}
}

func (h *localChatService) validatePublication(ctx context.Context, job pluginhost.Job, draft apphost.PublicationDraft) error {
	access := &localWorkspaceAccess{home: h.home, fishID: job.Context.Account, ownerID: job.Context.Requester}
	grant, err := access.resolve()
	if err != nil || job.Context.Thread != job.Context.Requester || localCheckpointKey(grant) != job.Context.Authorization {
		return errors.New("原作品的家目录授权已变化")
	}
	var origin localPublicationOrigin
	if json.Unmarshal(draft.Origin, &origin) != nil ||

		(!origin.CreatorDraft && origin.Source == nil) {
		return errors.New("原作品请求的来源已变化")
	}
	if origin.Source != nil {
		if origin.Request == "" || origin.Source.Account != grant.FishID || origin.Source.Sender != grant.OwnerID ||
			!companion.IsLocalOwnerThread(grant.OwnerID, origin.Source.Thread) ||
			job.Context.SourceVersions[origin.Source.EventID] != origin.Source.Revision ||
			!h.home.artifacts.sourceValid(localArtifact{Fish: grant.FishID, Owner: grant.OwnerID, Request: origin.Request, Source: origin.Source}) {
			return errors.New("原作品请求的来源已变化")
		}
		store, in, err := h.conversation()
		if err != nil || in.Account != grant.FishID || in.Sender != grant.OwnerID {
			return errors.New("原作品请求的主人身份已变化")
		}
		in.Thread = origin.Source.Thread
		in.TraceID, in.Source, in.MessageTime = origin.Request, origin.Source, origin.Source.OccurredAt
		proofs, err := h.requestMemoryEvidence(ctx, store, in)
		if err != nil {
			return err
		}
		if len(proofs) > 0 {
			return errors.New("跨来源查询结果仅供主人私下读取，不能用于应用公开发布")
		}
	}
	for _, observation := range origin.Observations {
		if h.observations == nil || h.observations.Check(ctx, apphost.ObservationResult{
			ConnectionRef: observation.ConnectionRef, ContentID: observation.ContentID, Field: observation.Field, GrantVersion: observation.GrantVersion,
		}) != nil {
			return errors.New("原作品引用的应用资料已撤权或变更")
		}
	}
	if err := h.checkPublicationNotices(ctx, grant.FishID, grant.OwnerID, origin.Notices); err != nil {
		return err
	}
	refs := append([]apphost.PublicationArtifact{}, draft.Artifacts...)
	if draft.Project != nil {
		refs = append(refs, *draft.Project)
	}
	for _, ref := range refs {
		// Before the claim, verify the immutable bytes. After claiming, the
		// source fence checks records only. Each transfer verifies its own
		// bytes again, so an N-file upload does not rehash all N files per open.
		if job.State == "submitting" {
			if _, _, _, err := h.publicationArtifactAccess(ctx, ref); err != nil {
				return err
			}
			continue
		}
		file, err := h.openPublicationArtifact(ctx, ref)
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return errors.New("成品读取未完成")
		}
	}
	if !access.current(grant) {
		return errors.New("家目录授权已变化")
	}
	return ctx.Err()
}

func (h *localChatService) publicationArtifactAccess(ctx context.Context, ref apphost.PublicationArtifact) (localArtifact, *localWorkspaceAccess, localWorkspaceGrant, error) {
	store := h.home.artifacts
	artifact, err := store.readRecord(ref.ID)
	if err != nil || localPublicationArtifact(artifact) != ref {
		return localArtifact{}, nil, localWorkspaceGrant{}, errors.New("成品来源或内容已变化")
	}
	access, ok := store.access(artifact)
	if !ok {
		return localArtifact{}, nil, localWorkspaceGrant{}, errors.New("成品不属于当前本机身份或来源已变化")
	}
	if err := h.checkArtifactNoticeSources(ctx, artifact); err != nil {
		return localArtifact{}, nil, localWorkspaceGrant{}, err
	}
	private, err := h.artifactMemoryEvidence(ctx, artifact)
	if err != nil {
		return localArtifact{}, nil, localWorkspaceGrant{}, err
	}
	if private {
		return localArtifact{}, nil, localWorkspaceGrant{}, errors.New("跨来源成品仅供主人私下读取，不能用于应用公开发布")
	}
	grant, err := access.resolve()
	return artifact, access, grant, err
}

func (h *localChatService) openPublicationArtifact(ctx context.Context, ref apphost.PublicationArtifact) (io.ReadCloser, error) {
	artifact, access, grant, err := h.publicationArtifactAccess(ctx, ref)
	if err != nil {
		return nil, err
	}
	store := h.home.artifacts
	if !store.checkArtifactLineage(artifact, ctx, false) {
		return nil, errors.New("成品依赖的素材来源或内容已变化")
	}
	file, err := store.open(ctx, artifact, func() bool { return access.current(grant) })
	if err != nil {
		return nil, err
	}
	if !store.artifactLineageValid(artifact) || h.checkArtifactNoticeSources(ctx, artifact) != nil {
		file.Close()
		return nil, errors.New("成品来源在校验期间已变化")
	}
	return file, nil
}
