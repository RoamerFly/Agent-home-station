package station

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/websession"
)

const localPublicationToolName = "app_publish"

func localPublicationTool() mcptools.Tool {
	return mcptools.NewTool(localPublicationToolName, "制作后用 draft 送审已登记的 artifact_ids，填写 app_id、title、body 和发布参数。targets 查询投稿连接；未授权时省略 connection_id，草稿仍会出现在该工作台。抖音填写 visibility、可选简介话题；B 站填写分区、标签、版权和可选封面。把 job_id 告知主人，由主人在发布审核中确认投稿。status 查询原任务。",
		`{"type":"object","properties":{"action":{"type":"string","enum":["targets","draft","list","submit","resume","status","cancel"]},"app_id":{"type":"string"},"connection_id":{"type":"string"},"title":{"type":"string"},"body":{"type":"string"},"project_artifact_id":{"type":"string"},"artifact_ids":{"type":"array","items":{"type":"string"}},"platform_options":{"oneOf":[{"type":"object","properties":{"category_id":{"type":"integer","minimum":1},"tags":{"type":"array","items":{"type":"string"}},"copyright":{"type":"integer","enum":[1,2],"description":"1 为原创，2 为转载"},"no_reprint":{"type":"boolean"},"source":{"type":"string","description":"转载出处"},"cover_url":{"type":"string","description":"B站封面上传接口返回的地址"}},"required":["category_id","tags","copyright"],"additionalProperties":false},{"type":"object","properties":{"visibility":{"type":"string","enum":["public","private","friends"]},"tags":{"type":"array","items":{"type":"string"}}},"required":["visibility"],"additionalProperties":false}]},"job_id":{"type":"string"},"after":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1}},"required":["action"],"additionalProperties":false}`)
}

type localPublicationInput struct {
	Action       string          `json:"action"`
	AppID        string          `json:"app_id"`
	ConnectionID string          `json:"connection_id"`
	Title        string          `json:"title"`
	Body         string          `json:"body"`
	ProjectID    string          `json:"project_artifact_id"`
	ArtifactIDs  []string        `json:"artifact_ids"`
	Options      json.RawMessage `json:"platform_options"`
	JobID        string          `json:"job_id"`
	After        int64           `json:"after"`
	Limit        int             `json:"limit"`
}

func (h *localChatService) publicationHost() (*apphost.Publisher, pluginhost.Invocation, error) {
	identity, err := h.home.identity.Read()
	if err != nil || identity.LocalOwner == nil || h.stopping.Load() {
		return nil, pluginhost.Invocation{}, errors.New("本机身份暂不可用")
	}
	actor := pluginhost.Invocation{Account: identity.FishID, Thread: identity.LocalOwner.ID, Requester: identity.LocalOwner.ID, Purpose: "local publication"}
	host, err := h.projectTools.forFish(identity.FishID)
	if err != nil {
		return nil, actor, err
	}
	publisher := apphost.NewPublisher(h.applications, host.store, h.validatePublication, h.openPublicationArtifact).RequireOwnerReview()
	if !h.legacySubmission {
		publisher = publisher.WorkManagement()
	}
	return coordinatePublication(publisher).WithRecoveryGuard(func(ctx context.Context, job pluginhost.Job, draft apphost.PublicationDraft) error {
		return h.validatePublication(ctx, job, apphost.PublicationDraft{Origin: draft.Origin})
	}), actor, nil
}

func (t *localToolSet) callPublication(ctx context.Context, raw json.RawMessage) (string, error) {
	if t.publications == nil || t.run == nil {
		return "", errors.New("本轮没有本地创作任务权限")
	}
	if err := t.run.CheckSource(ctx); err != nil {
		return "", err
	}
	var in localPublicationInput
	if strictLocalMemoryDecode(raw, &in) != nil {
		return "", errors.New("创作任务参数无效")
	}
	if !t.publications.legacySubmission && (in.Action == "targets" || in.Action == "resume" || in.Action == "submit" || in.Action == "draft" && (in.ConnectionID != "" || in.AppID != "")) {
		return "", apphost.ErrSubmissionPaused
	}
	publisher, actor, err := t.publications.publicationHost()
	if err != nil {
		return "", err
	}
	publisher = publisher.WithApplicationScope(t.allowsDraft)
	if in.Action == "draft" && !t.allowsDraft(in.AppID) {
		return "", apphost.ErrNotFound
	}
	if in.Action == "list" && in.AppID != "" && in.AppID != "local" && !t.allowsApplication(in.AppID) {
		return "", apphost.ErrNotFound
	}
	var out any
	switch in.Action {
	case "targets":
		out = map[string]any{"items": publisher.Discover(ctx)}
	case "list":
		if in.AppID == "" {
			in.AppID = "local"
		}
		if in.Limit == 0 {
			in.Limit = 20
		}
		out, err = publisher.List(ctx, actor, in.AppID, in.After, in.Limit)
	case "status", "cancel", "submit", "resume":
		if !artifactID("sha-"+in.JobID, "sha-") || in.AppID != "" || in.ConnectionID != "" || in.ProjectID != "" || len(in.ArtifactIDs) != 0 || len(in.Options) != 0 || in.Title != "" || in.Body != "" {
			return "", errors.New("请只提供原发布任务编号及操作。目标和成品以该任务记录为准")
		}
		if (in.Action == "submit" || in.Action == "resume") && t.inspectOnly {
			return "", errors.New("续办请先查询原 job_id，不能新增发布提交")
		}
		out, err = publisher.Action(ctx, actor, in.JobID, in.Action)
	case "draft":
		if in.JobID != "" || in.AppID == "" && in.ConnectionID != "" ||
			in.ConnectionID == "" && in.AppID != "" && in.AppID != "douyin" && in.AppID != "bilibili" {
			return "", errors.New("保存新草稿时，请同时提供应用和连接编号，或都留空保存到本机")
		}
		if t.inspectOnly {
			return "", errors.New("续办只能查询原草稿，新草稿需要新的请求")
		}
		grant, resolveErr := t.access.resolve()
		if resolveErr != nil {
			return "", resolveErr
		}
		source, ok := t.artifactSource(grant)
		if !ok || source == nil {
			return "", errors.New("当前请求来源不可用")
		}
		origin := t.publicationOrigin(source)
		encodedOrigin, _ := json.Marshal(origin)
		draft := apphost.PublicationDraft{Title: in.Title, Body: in.Body, Options: in.Options, Origin: encodedOrigin}
		if in.ConnectionID != "" {
			draft.Target, err = publisher.ResolveTarget(ctx, in.AppID, in.ConnectionID)
			if err != nil {
				return "", err
			}
		} else {
			draft.CreatorApp = in.AppID
		}
		for _, id := range in.ArtifactIDs {
			a, readErr := t.access.home.artifacts.read(id)
			if readErr != nil {
				return "", errors.New("指定成品不可用，请先登记并核对来源")
			}
			draft.Artifacts = append(draft.Artifacts, localPublicationArtifact(a))
		}
		if in.ProjectID != "" {
			a, readErr := t.access.home.artifacts.read(in.ProjectID)
			if readErr != nil {
				return "", errors.New("可编辑源文件不可用")
			}
			ref := localPublicationArtifact(a)
			draft.Project = &ref
		}
		actor.Authorization = localCheckpointKey(grant)
		actor.SourceVersions = map[string]int{source.EventID: source.Revision}
		actor.RequestKey = localCheckpointKey(localPublicationToolName, source.EventID, source.Revision, draft)
		out, err = publisher.Draft(ctx, actor, draft)
	default:
		return "", errors.New("请选择草稿、发布、查询或取消操作")
	}
	if err != nil {
		_, message := localPublicationFailure(err)
		return "", errors.New(message)
	}
	if err := t.run.CheckSource(ctx); err != nil {
		return "", err
	}
	return localProcessJSON(out)
}

func (h *localChatService) publicationRoutes(s *websession.Store, mux *http.ServeMux) {
	h.douyinPublicationReviewRoutes(s, mux)
	mux.HandleFunc("GET /api/local/publications/review", s.Protect(h.creatorPublicationReview))
	mux.HandleFunc("POST /api/local/publications/review", s.Protect(h.creatorPublicationReview))
	handler := s.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		publisher, actor, err := h.publicationHost()
		if err != nil {
			status, message := localPublicationFailure(err)
			websession.Fail(w, status, message)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		stop := context.AfterFunc(h.ctx, cancel)
		defer stop()
		var out any
		if r.Method == http.MethodGet {
			appID := r.URL.Query().Get("app_id")
			if appID == "" {
				appID = "local"
			}
			limit := 20
			if raw := r.URL.Query().Get("limit"); raw != "" {
				limit, err = strconv.Atoi(raw)
			}
			var after int64
			if raw := r.URL.Query().Get("after"); raw != "" {
				var parseErr error
				after, parseErr = strconv.ParseInt(raw, 10, 64)
				if parseErr != nil {
					err = parseErr
				}
			}
			if err != nil || limit < 1 || after < 0 {
				websession.Fail(w, http.StatusBadRequest, "页大小或续读位置无效")
				return
			}
			var tasks apphost.PublicationPage
			tasks, err = publisher.ListForOwner(ctx, actor, appID, after, limit)
			if appID == "local" && r.URL.Query().Get("creator_app") != "" {
				creatorApp := r.URL.Query().Get("creator_app")
				tasks.Items = slices.DeleteFunc(tasks.Items, func(task apphost.PublicationView) bool {
					return task.CreatorApp != creatorApp
				})
			}
			out = map[string]any{"tasks": tasks, "targets": publisher.Discover(ctx)}
		} else {
			var in struct {
				Action string `json:"action"`
				JobID  string `json:"job_id"`
			}
			if !websession.Decode(w, r, &in) {
				return
			}
			if in.JobID == "" && (in.Action == "share-bilibili" && h.applicationEnabled("bilibili") || in.Action == "share-douyin" && h.applicationEnabled("douyin")) {
				var added int
				var e error
				if in.Action == "share-douyin" {
					bridge := &localDouyinWebObservation{home: h.home}
					entry, ok := h.applications.Lookup("douyin")
					a, readErr := bridge.state(ctx)
					if !ok || readErr != nil || a.record.Paused || a.record.Detached || a.record.ConfirmedAt == "" {
						e = apphost.ErrPublicationIdentity
					} else {
						target := apphost.ConnectionRef{AppID: "douyin", InstallationID: entry.InstallationID, ConnectionID: a.connection.ID, AccountID: a.connection.AccountID}
						added, e = publisher.ShareConnectionHistory(ctx, actor, target)
					}
				} else {
					added, e = publisher.SharePublicationHistory(ctx, actor, "bilibili")
				}
				if e != nil {
					status, message := localPublicationFailure(e)
					websession.Fail(w, status, message)
					return
				}
				websession.Respond(w, 200, map[string]int{"added": added})
				return
			}
			if !artifactID("sha-"+in.JobID, "sha-") || (in.Action != "submit" && in.Action != "resume" && in.Action != "status" && in.Action != "cancel") {
				websession.Fail(w, http.StatusBadRequest, "请提供原发布任务编号，并选择发布、查询或取消")
				return
			}
			out, err = publisher.Action(ctx, actor, in.JobID, in.Action)
		}
		if err != nil {
			status, message := localPublicationFailure(err)
			websession.Fail(w, status, message)
			return
		}
		websession.Respond(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST /api/local/publications/creator-draft", s.Protect(h.saveCreatorPublication))
	mux.HandleFunc("GET /api/local/publications", handler)
	mux.HandleFunc("POST /api/local/publications", handler)
	mux.HandleFunc("POST /api/local/publications/reconcile", s.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in struct {
			JobID string `json:"job_id"`
			apphost.PublicationReconciliationQuery
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !websession.Decode(w, r, &in) {
			return
		}
		if !artifactID("sha-"+in.JobID, "sha-") {
			websession.Fail(w, http.StatusBadRequest, "请提供原发布任务编号")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		stop := context.AfterFunc(h.ctx, cancel)
		defer stop()
		publisher, actor, err := h.publicationHost()
		if err == nil {
			var out apphost.PublicationReconciliation
			out, err = publisher.ReconcileForOwner(ctx, actor, in.JobID, in.PublicationReconciliationQuery)
			if err == nil {
				websession.Respond(w, http.StatusOK, out)
				return
			}
		}
		status, message := localPublicationFailure(err)
		if errors.Is(err, apphost.ErrPublicationDenied) {
			message = "请先核验并启用原 B 站账号的发布授权"
		}
		websession.Fail(w, status, message)
	}))
}

func localPublicationFailure(err error) (int, string) {
	if errors.Is(err, apphost.ErrSubmissionPaused) {
		return http.StatusForbidden, err.Error()
	}
	switch {
	case errors.Is(err, apphost.ErrPublicationIdentity), errors.Is(err, apphost.ErrPublicationHistory), errors.Is(err, apphost.ErrPublicationRepeat):
		return http.StatusConflict, err.Error()
	case errors.Is(err, apphost.ErrPublicationReviewRequired):
		return http.StatusForbidden, "请在工作台打开发布审核，由主人确认后投稿"
	case errors.Is(err, apphost.ErrPublicationReconciliationInput):
		return http.StatusBadRequest, "请检查稿件编号、页码或页大小"
	case errors.Is(err, apphost.ErrPublicationReconciliationRead):
		return http.StatusBadGateway, "B 站未返回可核对的稿件信息，原任务仍待核对"
	case errors.Is(err, apphost.ErrPublicationDenied):
		return http.StatusForbidden, "目标应用未授予本任务发布权限，草稿保留在本机"
	case errors.Is(err, apphost.ErrPublicationInvalidDraft):
		return http.StatusBadRequest, "草稿来源、家目录授权或成品内容无法核对，未提交发布"
	case errors.Is(err, apphost.ErrPublicationOwnership):
		return http.StatusForbidden, "该发布任务不属于当前本机主人"
	case errors.Is(err, apphost.ErrNotFound):
		return http.StatusNotFound, "没有找到原发布任务或目标连接"
	case errors.Is(err, apphost.ErrPublicationUnavailable):
		return http.StatusServiceUnavailable, "目标应用尚未提供可用的发布接口，原任务保留"
	case errors.Is(err, apphost.ErrPublicationReceipt):
		return http.StatusConflict, "应用返回的作品回执与原任务不一致，请查询原任务，不能重新发布"
	case errors.Is(err, pluginhost.ErrRequestConflict):
		return http.StatusConflict, "原请求已绑定其他草稿，不能覆盖"
	case errors.Is(err, apphost.ErrPublicationConflict):
		return http.StatusConflict, "原任务状态已变化，请查询原任务"
	default:
		return http.StatusConflict, "创作任务暂不可用，原记录保留，请查询原任务后续办"
	}
}
