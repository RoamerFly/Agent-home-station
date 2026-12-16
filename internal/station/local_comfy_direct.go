package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/identity"
	"wechat-bot/internal/websession"
)

// comfyDirect executes the already registered workstation tool without
// starting another model conversation for a WeChat tool call. Its source and
// checkpoint are the same durable local records used by the normal chat path.
func (h *localChatService) comfyDirect(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.stopping.Load() {
		websession.Fail(w, http.StatusServiceUnavailable, "工作站正在停止")
		return
	}
	var request struct {
		comfyCaller
		comfyHistoryPage
		ArtifactID string                     `json:"artifact_id,omitempty"`
		RequestID  string                     `json:"request_id"`
		AppID      string                     `json:"app_id,omitempty"`
		SharedOnly bool                       `json:"shared_only,omitempty"`
		Action     string                     `json:"action"`
		WorkflowID string                     `json:"workflow_id"`
		Inputs     map[string]json.RawMessage `json:"inputs"`
		JobID      string                     `json:"job_id"`
		JobAction  string                     `json:"job_action"`
		Title      string                     `json:"title"`
		Arguments  json.RawMessage            `json:"arguments"`
	}
	if !websession.Decode(w, r, &request) {
		return
	}
	if request.comfyHistoryPage != (comfyHistoryPage{}) && (request.Action != "jobs" || request.Limit < 0 || request.BeforeJobID != "" && !validLocalRVCHex(request.BeforeJobID, 64)) {
		websession.Fail(w, 400, "ComfyUI 历史分页参数无效")
		return
	}
	if !identity.ValidPathID(request.RequestID) || len(request.RequestID) > 128 {
		websession.Fail(w, http.StatusBadRequest, "ComfyUI 请求编号无效")
		return
	}
	if !request.comfyCaller.valid(request.AppID, request.Action, request.JobID) || (request.Action != "artifact" && request.ArtifactID != "") {
		websession.Fail(w, 400, "ComfyUI 会话标识无效")
		return
	}
	if request.AppID != "" && companion.LocalCreatorThread("owner", request.AppID) == "" {
		websession.Fail(w, http.StatusBadRequest, "创作者工作台标识无效")
		return
	}
	// Owner status and cancellation remain available after the application is paused.
	if request.AppID != "" && request.Action != "job" && request.Action != "jobs" && !h.applicationEnabled(request.AppID) {
		websession.Fail(w, 409, "工作台未登记或已暂停，请在应用中心检查状态")
		return
	}
	var tool string
	var args json.RawMessage
	switch request.Action {
	case "artifact":
		if request.Scope == "" || request.JobID != "" || !strings.HasPrefix(request.ArtifactID, "work-") || !validLocalRVCHex(strings.TrimPrefix(request.ArtifactID, "work-"), 64) {
			websession.Fail(w, 400, "需要微信会话和成品编号")
			return
		}
		id, ok := h.comfyAttachmentJob(r.Context(), request.comfyCaller, request.ArtifactID)
		if !ok {
			websession.Fail(w, 409, "该会话没有可用成品")
			return
		}
		websession.Respond(w, 200, map[string]any{"result": map[string]any{"artifact_id": request.ArtifactID, "job_id": id, "wechat_scope": request.Scope}})
		return
	case "workflows":
		if request.WorkflowID != "" || request.JobID != "" || request.Title != "" || len(request.Inputs) != 0 {
			websession.Fail(w, http.StatusBadRequest, "工作流列表不需要其他参数")
			return
		}
		tool, args = localComfyListTool, json.RawMessage(`{}`)
	case "models", "files", "register":
		if request.WorkflowID != "" || request.JobID != "" || request.Title != "" || len(request.Inputs) != 0 || len(request.Arguments) == 0 {
			websession.Fail(w, http.StatusBadRequest, "ComfyUI 文件或模型参数无效")
			return
		}
		switch request.Action {
		case "models":
			tool = localComfyModelsTool
		case "files":
			tool = localComfyFilesTool
		case "register":
			tool = localComfyRegisterTool
		}
		args = request.Arguments
	case "run":
		if request.WorkflowID == "" || request.JobID != "" {
			websession.Fail(w, http.StatusBadRequest, "请指定 ComfyUI 工作流")
			return
		}
		tool = localComfyStartTool
		args, _ = json.Marshal(map[string]any{"workflow_id": request.WorkflowID, "inputs": request.Inputs, "title": request.Title})
	case "job":
		if request.WorkflowID != "" || request.Title != "" || len(request.Inputs) != 0 {
			websession.Fail(w, http.StatusBadRequest, "ComfyUI 作业参数无效")
			return
		}
		if request.JobAction == "" {
			request.JobAction = "status"
		}
		if request.JobAction != "status" && request.JobAction != "cancel" {
			websession.Fail(w, http.StatusBadRequest, "ComfyUI 作业操作无效")
			return
		}
		tool = localComfyJobTool
		args, _ = json.Marshal(map[string]string{"job_id": request.JobID, "action": request.JobAction})
	case "jobs":
		if request.JobID != "" || request.WorkflowID != "" || request.Title != "" || len(request.Inputs) != 0 {
			websession.Fail(w, http.StatusBadRequest, "ComfyUI 作业列表不需要其他参数")
			return
		}
	default:
		websession.Fail(w, http.StatusBadRequest, "ComfyUI 操作无效")
		return
	}
	resources := request.Action == "files" || request.Action == "register" || request.Action == "models"
	if request.Action != "job" && request.Action != "jobs" {
		grants, err := h.grants.load()
		if err != nil || !grants.Media || resources && (!grants.Files || request.SharedOnly) {
			websession.Fail(w, http.StatusForbidden, "本次操作所需的文件或媒体授权未开启")
			return
		}
	}
	var pendingView map[string]any
	if request.Action == "jobs" || request.Action == "job" && request.JobAction == "status" {
		view, err := h.comfyDirectSnapshot(r.Context(), request.JobID, request.AppID, request.comfyCaller, request.comfyHistoryPage)
		if err != nil {
			websession.Fail(w, http.StatusConflict, "ComfyUI 作业查询失败："+comfyDirectReason(err))
			return
		}
		// Active progress remains readable without the foreground chat lock.
		// Terminal backend results enter the normal checkpointed tool path below
		// so the artifact is registered before the job reports completion.
		if request.Action == "job" && request.JobAction == "status" {
			if state, _ := view["state"].(string); state == "finalizing" ||
				(state == "failed" || state == "cancelled") && view["persisted_state"] != nil {
				pendingView = view
				// Finalize the same job selected by the scoped latest-job lookup.
				if request.JobID == "" {
					request.JobID, _ = view["job_id"].(string)
					args, _ = json.Marshal(map[string]string{"job_id": request.JobID, "action": "status"})
				}
			}
		}
		if pendingView == nil {
			websession.Respond(w, http.StatusOK, map[string]any{"result": view})
			return
		}
	}
	if !h.tryForegroundTurn(r.Context()) {
		if pendingView != nil {
			websession.Respond(w, http.StatusOK, map[string]any{"result": pendingView})
			return
		}
		websession.Fail(w, http.StatusConflict, "当前工作站会话正在处理，请稍后查询原作业")
		return
	}
	defer h.turn.Unlock()
	store, input, err := h.conversation()
	if err != nil {
		websession.Fail(w, http.StatusConflict, "本机身份或记录不可用")
		return
	}
	if request.AppID != "" {
		input.Thread = companion.LocalCreatorThread(input.Sender, request.AppID)
	}
	// Keep only a digest in the local transcript. The actual arguments remain
	// in the tool checkpoint and project job rather than bloating future chats.
	actionKey := request.Action
	if request.Scope != "" {
		actionKey += ":" + request.Scope
	}
	if request.SharedOnly {
		actionKey = "shared:" + actionKey
	}
	digest := sha256.Sum256(append([]byte(actionKey+":"), args...))
	text := "微信 ComfyUI 工具调用 " + request.Action + " " + hex.EncodeToString(digest[:])
	if request.AppID != "" {
		text = "创作者工作台 ComfyUI " + request.Action + " " + hex.EncodeToString(digest[:])
	}
	input.Text, input.OriginalText, input.TraceID = text, &text, request.RequestID
	input.MessageTime = time.Now().UTC().Format(time.RFC3339Nano)
	input.Source = &companion.SourceRef{MessageID: request.RequestID}
	prior, err := store.LocalConversationRequest(r.Context(), input, request.RequestID)
	if err != nil {
		websession.Fail(w, http.StatusConflict, "原 ComfyUI 请求来源不可用")
		return
	}
	if prior != nil {
		if prior.InputText != text {
			// Releases before the direct route used this same stable request ID
			// for a local chat instruction. Surface its existing state instead
			// of starting another model or submitting the same render twice.
			if request.Action == "run" && strings.HasPrefix(prior.InputText, "调用本机 project_comfy_run，") {
				state := "legacy_in_progress"
				if prior.Completed {
					state = "legacy_completed"
				}
				// A legacy model reply can contain private workflow details.
				// Only report the deduplication state across authorization changes.
				websession.Respond(w, http.StatusOK, map[string]any{"result": map[string]any{"state": state}, "reused": true})
				return
			}
			websession.Fail(w, http.StatusConflict, "同一 ComfyUI 请求编号的参数已变化")
			return
		}
		input.MessageTime = prior.OccurredAt
		if prior.Completed && (resources || request.Action == "workflows") {
			// A completed read may contain data no longer granted. Never
			// replay stored contents or apply an old mutation a second time.
			websession.Fail(w, http.StatusConflict, "该资源请求已处理，请使用新请求编号重新查阅当前状态")
			return
		}
		if prior.Completed {
			if len(prior.Messages) != 1 || !json.Valid([]byte(prior.Messages[0])) {
				websession.Fail(w, http.StatusConflict, "原 ComfyUI 请求结果不可用")
				return
			}
			websession.Respond(w, http.StatusOK, map[string]any{"result": json.RawMessage(prior.Messages[0]), "reused": true})
			return
		}
	}
	if err := store.Observe(input, localConversationConfig(""), time.Now().UTC()); err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "ComfyUI 请求未能保存")
		return
	}
	run, err := store.OpenLocalToolRun(r.Context(), input, prior == nil)
	if err != nil || run == nil || !run.Tracked {
		websession.Fail(w, http.StatusServiceUnavailable, "ComfyUI 工具检查点不可用")
		return
	}
	input.Source, _ = store.SourceForInput(input)
	tools := h.tools(store, input)
	tools.run = run
	tools.comfySharedOnly = request.SharedOnly
	tools.comfyCaller = request.comfyCaller
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	result, err := tools.callLocalComfy(ctx, tool, args)
	if err != nil || !json.Valid([]byte(result)) {
		websession.Fail(w, http.StatusConflict, "ComfyUI 工具执行未完成："+comfyDirectReason(err))
		return
	}
	saved := result
	if resources || request.Action == "workflows" {
		if err := tools.ValidateGenerationSources(ctx); err != nil {
			websession.Fail(w, http.StatusConflict, "资源授权已变化")
			return
		}
		saved = `{"resource_checked":true}`
	}
	if err := store.AcceptLocalConversation(ctx, input, []string{saved}, localConversationConfig(""), time.Now().UTC()); err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "ComfyUI 作业已执行但结果未能保存，请按原请求编号查询")
		return
	}
	websession.Respond(w, http.StatusOK, map[string]any{"result": json.RawMessage(result)})
}

// WeChat may stage only a still-live output of its own completed job. The
// artifact store records the producing job, so this never scans unrelated jobs.
func (h *localChatService) comfyAttachmentJob(ctx context.Context, caller comfyCaller, id string) (string, bool) {
	grants, err := h.grants.load()
	if err != nil || !grants.Media || h.projectTools == nil || h.home.artifacts == nil {
		return "", false
	}
	_, in, err := h.conversation()
	if err != nil {
		return "", false
	}
	host, err := h.projectTools.forFish(in.Account)
	if err != nil {
		return "", false
	}
	a, err := h.home.artifacts.read(id)
	if err != nil || a.ID != id || a.Owner != in.Sender || a.Fish != in.Account || !validLocalRVCHex(a.Request, 64) || !h.home.artifacts.sourceValid(a) {
		return "", false
	}
	job, err := host.store.Job(ctx, a.Request)
	if err != nil || job.Plugin != localComfyPackage || job.Tool != localComfyCapability || job.Context.Account != in.Account || job.Context.Requester != in.Sender || job.Context.Thread != in.Thread ||
		!caller.allows(job, in.Thread) || job.State != "completed" || job.CancelRequested || !slices.Contains(job.Artifacts, id) {
		return "", false
	}
	return job.ID, true
}

func comfyDirectReason(err error) string {
	if err == nil {
		return "工具未返回有效结果"
	}
	var safe interface{ SafeToolFailure() (string, string) }
	if errors.As(err, &safe) {
		code, _ := safe.SafeToolFailure()
		if code != "" {
			return code
		}
	}
	// The owner can inspect the workstation log for the underlying exception.
	return "comfy_direct_failed"
}
