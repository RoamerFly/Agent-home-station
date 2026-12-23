package station

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/websession"
)

func (h *localChatService) creatorPublicationReview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost && !h.legacySubmission {
		websession.Fail(w, http.StatusForbidden, apphost.ErrSubmissionPaused.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	publisher, actor, err := h.publicationHost()
	if err != nil {
		status, message := localPublicationFailure(err)
		websession.Fail(w, status, message)
		return
	}
	valid := func(app, id string) bool {
		return companion.LocalCreatorThread("owner", app) != "" && artifactID("sha-"+id, "sha-")
	}
	if r.Method == http.MethodGet {
		app, id := r.URL.Query().Get("app_id"), r.URL.Query().Get("job_id")
		if !valid(app, id) {
			websession.Fail(w, http.StatusBadRequest, "请提供应用和原草稿编号")
			return
		}
		review, err := publisher.ReviewForOwner(ctx, actor, app, id)
		if err != nil {
			status, message := localPublicationFailure(err)
			websession.Fail(w, status, message)
			return
		}
		var targets []apphost.ConnectionRef
		for _, target := range publisher.Discover(ctx) {
			if target.AppID == app && (review.Task.Target.AppID == "" || review.Task.Target == target) {
				targets = append(targets, target)
			}
		}
		options := review.Options
		if len(options) == 0 {
			options = json.RawMessage("{}")
		}
		websession.Respond(w, http.StatusOK, struct {
			apphost.PublicationReview
			PlatformOptions json.RawMessage         `json:"platform_options"`
			Targets         []apphost.ConnectionRef `json:"targets"`
		}{review, options, targets})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in apphost.PublicationApproval
	if !websession.Decode(w, r, &in) {
		return
	}
	if !valid(in.AppID, in.JobID) || in.Revision <= 0 || !artifactID("sha-"+in.Manifest, "sha-") || in.ConnectionID == "" {
		websession.Fail(w, http.StatusBadRequest, "审核草稿已变化，请重新打开审核窗口")
		return
	}
	if in.AppID == "douyin" {
		if _, err := localDouyinPublicationOptions(in.Options); err != nil {
			websession.Fail(w, http.StatusBadRequest, "请选择抖音可见范围，话题名称内请去掉空格")
			return
		}
	}
	result, err := publisher.ApproveAndSubmit(ctx, actor, in)
	if err != nil {
		status, message := localPublicationFailure(err)
		websession.Fail(w, status, message)
		return
	}
	websession.Respond(w, http.StatusOK, result)
}
