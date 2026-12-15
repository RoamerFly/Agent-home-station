package station

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"wechat-bot/internal/billing"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/websession"
)

type localTurnResponse struct {
	RequestID string   `json:"request_id"`
	Messages  []string `json:"messages"`
	Status    string   `json:"status"`
	Reason    string   `json:"reason,omitempty"`
	Warning   string   `json:"warning,omitempty"`
}

// These messages are selected by the host. Underlying model, store and tool
// errors must not leak credentials or local paths to HTTP or task consumers.
type localTurnError struct {
	status  int
	code    string
	stage   string
	message string
}

func (e *localTurnError) Error() string { return e.message }
func (e *localTurnError) SafeToolFailure() (string, string) {
	code := e.code
	if code == "" {
		code = "local_turn_failed"
	}
	return code, e.message
}

func writeLocalTurnResponse(w http.ResponseWriter, response localTurnResponse, err error) {
	if err != nil {
		var failure *localTurnError
		if !errors.As(err, &failure) {
			failure = &localTurnError{status: 502, code: "local_turn_failed", stage: "conversation", message: "本轮聊天处理未完成，原消息保留，可查看后重试"}
		}
		if failure.code == "" {
			websession.Fail(w, failure.status, failure.message)
		} else {
			websession.Respond(w, failure.status, map[string]string{"error": failure.message, "code": failure.code, "stage": failure.stage})
		}
		return
	}
	// Retain the original response shape, including an empty warning on a
	// completed turn and an empty reason on a no-reply decision.
	out := map[string]any{"request_id": response.RequestID, "messages": response.Messages, "status": response.Status}
	if response.Status == "no_reply" {
		out["reason"] = response.Reason
	} else {
		out["warning"] = response.Warning
	}
	websession.Respond(w, http.StatusOK, out)
}

// generateLocalTurn is the single model, billing, validation and acceptance
// pipeline for an admitted user turn and a host-verified continuation. Callers
// retain turn serialization and must supply the actual original source/run;
// this helper never observes a fabricated user message.
func (h *localChatService) generateLocalTurn(ctx context.Context, store *companion.Store, in companion.Input, run *companion.LocalToolRun, continuationID string, active func() bool, selections ...localChatModelSelection) (localTurnResponse, error) {
	response := localTurnResponse{RequestID: in.TraceID}
	fail := func(status int, message string) (localTurnResponse, error) {
		return response, &localTurnError{status: status, message: message}
	}
	if run == nil || store == nil {
		return fail(503, "工具检查点无法核验，未执行本轮工具")
	}
	if continuationID != "" {
		if err := h.checkLocalTaskContinuation(ctx, store, in, continuationID); err != nil {
			return fail(409, "后台任务状态或授权已变化，未继续处理")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	tools := h.tools(store, in)
	tools.run = run
	tools.bindNativeProject(active)
	if continuationID == "" && in.TaskID == "" && !in.HistoricalReview && !in.BackgroundResult && in.OriginThread == "" && !in.SilentExecution && in.RecoveryPrivacy == nil && in.ReplayNonce == "" {
		tools.bindReaders(active)
	}
	defer tools.closeExternalMCP()
	if err := tools.restoreMemoryEvidence(ctx); err != nil {
		return fail(409, "原请求的跨来源资料或授权已变化，未调用模型")
	}
	settings, err := h.models.View()
	if err != nil {
		return fail(409, "本机模型配置不可读，原文件保留")
	}
	selection := localChatModelSelection{}
	if len(selections) != 0 {
		selection = selections[0]
	}
	if err := selection.apply(&settings); err != nil {
		return fail(400, err.Error())
	}
	manifest, err := h.readRequestManifest(in, in.TraceID)
	if err != nil {
		return fail(409, "原请求的应用范围不可读，未调用模型")
	}
	var appRole localAppPersona
	creator := false
	standaloneCreator := false
	if manifest != nil && isCreatorPersonaApp(manifest.AppID) {
		if !h.applicationEnabled(manifest.AppID) {
			return fail(409, "应用未登记或已暂停，未调用模型")
		}
		appRole, err = (localAppPersonaStore{dir: h.home.dataDir}).View(manifest.AppID)
		if err != nil {
			return fail(409, "应用内角色设定不可读，未调用模型")
		}
		tools.appRoles = map[string]localAppPersona{manifest.AppID: appRole}
		creator = in.Thread == companion.LocalCreatorThread(in.Sender, manifest.AppID)
		standaloneCreator = creator && !appRole.IncludeWorkstation
	}
	var model companion.LanguageModel
	if h.modelFactory != nil {
		model, err = h.modelFactory()
	} else {
		model, settings, err = h.models.clientSnapshotForRole(selection, !standaloneCreator)
	}
	if err != nil {
		return fail(503, "请先保存有效的本机模型配置和 Key；没有调用模型")
	}
	if client, ok := model.(interface{ CloseIdleConnections() }); ok {
		defer client.CloseIdleConnections()
	}
	currentModel := h.models.modelGuard(settings, !standaloneCreator && h.modelFactory == nil)
	tools.modelGuard = func(ctx context.Context) error {
		if active != nil && !active() {
			return errModelScopeChanged
		}
		return currentModel(ctx)
	}
	persona := settings.Persona
	if standaloneCreator {
		persona = "在当前创作者工作台与账号主人协作，按应用内角色设定交流。"
	}
	c := localConversationConfig(persona)
	if settings.DirectMediaInput {
		tools.directMedia, _ = model.(*deepseek.Client)
	}
	c.TaskReasoning = settings.TaskReasoning
	prompt := "你是大肥鱼，在工作站与本机主人交谈。按需使用工具、记忆、家目录和已连接应用。成品存 works/，模板存 templates/，过程草稿和日志存 Temp/；已登记成品回复实际 artifact_id；微信投递另查回执。"
	if creator {
		prompt = "在当前创作者工作台与账号主人协作。按需使用工具和记忆，分析创作兴趣时用 app_observe 的 own_creative_works 读取本人作品。成品存 works/，模板存 templates/，过程草稿存 Temp/。"
	}
	if manifest != nil && isCreatorPersonaApp(manifest.AppID) {
		if creator {
			prompt += "\n当前创作者工作台应用为 " + manifest.AppID + "。按需查询该应用作品与发布任务。"
			if appRole.Persona != "" {
				prompt += "\n应用内角色设定在本应用的表达与创作偏好中优先"
				if !standaloneCreator {
					prompt += "，主角色设定补足其余内容"
				}
				prompt += "：\n" + appRole.Persona
			} else if standaloneCreator {
				prompt += "\n未设置应用角色，使用中性表达，不代入其他身份。"
			}
		} else {
			prompt += applicationPersonaSupplement(appRole)
		}
	}
	if tools.memoryLinked {
		prompt += "主人已明确关联先前回复。需要跨来源原文时，先用 app_memory 的 linked_sources 核对来源，再用 search、read 查询。"
	}
	engine, err := companion.New(c, store, model, prompt)
	if err != nil {
		return fail(503, "本地聊天引擎未能准备，原始记录保留")
	}
	tools.inspectOnly = !run.Tracked
	if continuationID == "" {
		for _, op := range run.Operations {
			if op.Tool != localWechatMemoryTool && op.Tool != localMemoryLinkTool {
				tools.inspectOnly = true
			}
		}
	}
	if continuationID != "" {
		// A verified new process result admits the next stage of the same
		// authorized task. Existing checkpoints still deduplicate old effects.
		tools.continuationGuard = func(ctx context.Context) error { return h.checkLocalTaskContinuation(ctx, store, in, continuationID) }
	}
	engine.Tools = tools
	purpose := "local_conversation"
	if continuationID != "" {
		purpose = "local_task_continuation"
	}
	modelConfig := h.models.creatorBillingConfig(settings)
	var usageErr error
	ctx = deepseek.WithUsageObserver(deepseek.WithPurpose(ctx, purpose), func(u deepseek.Usage) {
		dir := stationBillingDir(h.home.dataDir)
		err := os.MkdirAll(dir, 0700)
		var ledger *billing.Store
		if err == nil {
			ledger, err = billing.Open(dir)
		}
		if err == nil {
			err = ledger.Record(modelConfig, u)
		}
		usageErr = errors.Join(usageErr, err)
	})
	if creator {
		ctx = deepseek.WithUsageObserver(ctx, h.creatorTextUsage(settings, creatorPlatformAccount{Fish: in.Account, Owner: in.Sender, App: manifest.AppID}, "", "chat"))
		ctx = withCreatorVisualUsage(ctx, manifest.AppID, "")
	}
	decision, err := engine.Respond(ctx, in)
	if err != nil {
		message, code := "本轮聊天处理未完成，原消息保留，可查看后重试", "local_turn_failed"
		var changed *companion.GenerationEvidenceChangedError
		if errors.As(err, &changed) {
			return response, &localTurnError{status: 409, code: "generation_evidence_changed", stage: "conversation", message: "本轮使用的资料或授权已变化，已暂停生成，原消息和已完成操作保留"}
		}
		if diagnostic, ok := deepseek.ErrorDiagnostics(err); ok {
			message, code = deepseek.UserMessage(err)+"；原消息保留，可查看后重试", diagnostic.Code
		} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			message, code = "本轮生成已取消或超时，原消息保留", "local_turn_cancelled"
		}
		return response, &localTurnError{status: 502, code: code, stage: "conversation", message: message}
	}
	if active != nil && !active() {
		return fail(409, "登录或主人身份已变化，原消息保留")
	}
	if decision.Action != "reply" || len(decision.Messages) == 0 || len(decision.MediaIDs) != 0 || decision.ImageID != "" {
		response.Messages, response.Status, response.Reason = []string{}, "no_reply", decision.Reason
		return response, nil
	}
	_, current, err := h.conversation()
	if err != nil || current.Account != in.Account || current.Sender != in.Sender {
		return fail(409, "本机身份已变更，本次结果未写入聊天")
	}
	if proof, ok := decision.GenerationEvidence(); ok {
		if err = engine.ValidateGenerationEvidence(ctx, proof); err != nil {
			return fail(409, "对话来源已更正或遗忘，本次结果未写入聊天")
		}
	}
	if err = tools.checkAppObservations(ctx); err != nil {
		return fail(409, "应用读取授权已变化，本次回复未写入聊天")
	}
	if err := tools.modelGuard(ctx); err != nil {
		return fail(409, "登录或模型设置已变化，本次回复未写入聊天")
	}
	in.RequestScopedReply = tools.RequestScopedMemory()
	if continuationID != "" {
		if err = h.checkLocalTaskContinuation(ctx, store, in, continuationID); err != nil {
			return fail(409, "后台任务状态或授权已变化，本次结果未写入聊天")
		}
		err = store.AcceptLocalContinuation(ctx, in, continuationID, decision.Messages, c, time.Now().UTC())
	} else {
		err = store.AcceptLocalConversation(ctx, in, decision.Messages, c, time.Now().UTC())
	}
	if err != nil {
		return fail(503, "回复未能写入本地记录，请先刷新核对，原消息保留")
	}
	response.Messages, response.Status = decision.Messages, "completed"
	if usageErr != nil {
		response.Warning = "回复已保存，但本次用量记录写入失败"
	}
	return response, nil
}
