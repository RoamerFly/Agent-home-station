package station

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/websession"
)

func (h *localChatService) saveCreatorPublication(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in localPublicationInput
	if !websession.Decode(w, r, &in) {
		return
	}
	if companion.LocalCreatorThread("owner", in.AppID) == "" || len(in.ArtifactIDs) != 1 || in.ProjectID != "" ||
		strings.TrimSpace(in.Title) == "" || in.ConnectionID == "" && len(in.Options) != 0 {
		websession.Fail(w, http.StatusBadRequest, "请选择应用和一个已登记视频，填写标题；平台发布须选择已授权账号")
		return
	}
	if !h.applicationEnabled(in.AppID) {
		websession.Fail(w, 409, "应用未登记或已暂停，请先在应用中心检查状态")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	publisher, actor, err := h.publicationHost()
	if err != nil {
		websession.Fail(w, http.StatusConflict, "发布服务暂不可用")
		return
	}
	var target apphost.ConnectionRef
	creatorApp := ""
	if in.ConnectionID == "" {
		creatorApp = in.AppID
	} else {
		target, err = publisher.ResolveTarget(ctx, in.AppID, in.ConnectionID)
		if err != nil {
			websession.Fail(w, http.StatusConflict, "应用发布授权已变化，请刷新")
			return
		}
	}
	access := &localWorkspaceAccess{home: h.home, fishID: actor.Account, ownerID: actor.Requester}
	grant, err := access.resolve()
	if err != nil {
		websession.Fail(w, http.StatusConflict, "工作空间授权不可用")
		return
	}
	artifact, err := h.home.artifacts.read(in.ArtifactIDs[0])
	ext := strings.ToLower(filepath.Ext(artifact.Name))
	if err != nil || artifact.Fish != grant.FishID || artifact.Owner != grant.OwnerID || (ext != ".mp4" && (in.AppID != "douyin" || ext != ".webm")) {
		websession.Fail(w, http.StatusBadRequest, "请选择该账号可用的视频成品")
		return
	}
	origin := localPublicationOrigin{Request: artifact.Request, Source: artifact.Source, CreatorDraft: true}
	if artifact.Source != nil {
		actor.SourceVersions = map[string]int{artifact.Source.EventID: artifact.Source.Revision}
	}
	draft := apphost.PublicationDraft{
		Target: target, CreatorApp: creatorApp, Title: strings.TrimSpace(in.Title), Body: strings.TrimSpace(in.Body), Options: in.Options,
		Artifacts: []apphost.PublicationArtifact{localPublicationArtifact(artifact)},
	}
	draft.Origin, _ = json.Marshal(origin)
	actor.Authorization = localCheckpointKey(grant)
	actor.RequestKey = localCheckpointKey("creator-workbench-draft", draft)
	view, err := publisher.Draft(ctx, actor, draft)
	if err != nil {
		status, message := localPublicationFailure(err)
		websession.Fail(w, status, message)
		return
	}
	websession.Respond(w, http.StatusOK, view)
}
