package station

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	douyinapp "wechat-bot/connected-apps/douyin/adapter"
	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/stationruntime"
)

const (
	nativeComfyName          = "local_comfy"
	nativeMusicName          = "local_yue"
	nativeExternalName       = "local_registered_external"
	nativeWebName            = "public_web"
	nativeShareName          = "public_share"
	nativeMediaName          = "project_workspace_media"
	nativeRVCName            = "project_workspace_rvc"
	nativeVoiceName          = "project_workspace_voice"
	nativeSpeechName         = "project_workspace_synthesize"
	nativeTranscriptName     = "project_workspace_transcribe"
	nativeDocumentOutputName = "project_workspace_document_output"
	nativeAudioName          = "project_workspace_audio"
	nativeDocumentName       = "project_workspace_document"
	nativeQueryName          = "project_workspace_query"
	nativeChangeName         = "project_workspace_change"
	nativeTaskName           = "project_workspace_task"
	nativeRunName            = "project_workspace_run"
)

type localToolSet struct {
	native                      *nativeTurn
	directMedia                 *deepseek.Client
	memory                      companion.ToolAccess
	files                       *localWorkspaceFileTools
	process                     *localProcessTools
	processError                error
	projectTools                *localProjectTools
	access                      *localWorkspaceAccess
	python                      string
	run                         *companion.LocalToolRun
	traceID                     string
	threadID                    string
	creatorApp                  string
	appRoles                    map[string]localAppPersona
	modelGuard                  func(context.Context) error
	inspectOnly                 bool
	store                       *companion.Store
	wechat                      *stationWechat
	observations                *apphost.Observer
	appReads                    []apphost.ObservationResult
	noticeReads                 []localDouyinNoticeProof
	douyinRoundProofs           []localDouyinRoundContextProof
	douyinRoundContextReads     map[string]localDouyinRoundContextRead
	douyinRoundContextCompleted map[string]localDouyinRoundContextRead
	douyinVideoCheckProofs      []localDouyinVideoCheckProof
	wechatMemoryProofs          []localWechatMemoryProof
	wechatMemoryRefs            map[string]localWechatMemoryReference
	wechatMemoryPages           map[string]localWechatMemoryPage
	douyinMemoryRequested       bool
	douyinMemoryOrigin          func(context.Context) error
	creatorNoticeOrigin         func(context.Context) error
	douyinMemoryProofs          map[localDouyinMemoryProof]struct{}
	douyinMemoryRefs            map[string]localDouyinMemoryReference
	douyinMemoryPages           map[string]localDouyinMemoryPage
	memoryLinked                bool
	publications                *localChatService
	requestTime                 time.Time
	continuationGuard           func(context.Context) error
	mcpSessions                 map[string]*stationMCPSession
	// catalog is the application index injected with the workspace note. It
	// carries names and switch state only; no application content is loaded.
	catalog map[string]any
	// grants are the owner's general-capability consents for this turn. Groups
	// the owner withdrew never reach the tool surface.
	grants          localToolGrants
	homeRevision    uint64
	fileEvidence    *localWorkspaceGrant
	mediaChecks     map[string]func(context.Context) error
	readers         *readerTurn
	audioEvidence   []localAudioProof
	sourceEvidence  []localSourceGrant
	comfySharedOnly bool
	comfyCaller     comfyCaller
	comfyEvidence   *comfyResourceEvidence
	// Application turns can call workstation tools, but never manage their lifecycle.
	publicUseOnly bool
}

// Local owner actions already pass the actual tool's grant checks. Reuse the
// runner's existing autonomous loop instead of a zero/default tool-call quota.
func (*localToolSet) AutonomousActions() bool { return true }

func (t *localToolSet) localThread(owner string) string {
	if companion.IsLocalOwnerThread(owner, t.threadID) {
		return t.threadID
	}
	return owner
}

func (t *localToolSet) RequestScopedMemory() bool {
	return t.memoryLinked || len(t.wechatMemoryProofs) > 0 || len(t.douyinMemoryProofs) > 0 || len(t.noticeReads) > 0 || len(t.douyinRoundProofs) > 0 || len(t.douyinVideoCheckProofs) > 0
}

func (h *localChatService) tools(store *companion.Store, in companion.Input) *localToolSet {
	access := &localWorkspaceAccess{home: h.home, fishID: in.Account, ownerID: in.Sender}
	h.mu.Lock()
	var err error
	if h.processes == nil && !h.closed && !h.stopping.Load() {
		h.processes, err = newLocalProcessTools(access, h.home.dataDir, h.windows)
	}
	process := h.processes
	python := ""
	if h.windows != nil {
		python = filepath.Join(filepath.Dir(h.windows.Pythonw), "python.exe")
	}
	h.mu.Unlock()
	tools := &localToolSet{
		memory: newLocalMemoryTools(store, in), files: newLocalFileTools(access), process: process,
		access: access, processError: err, python: python, traceID: in.TraceID, threadID: in.Thread,
		store: store, grants: h.grants.View(),
	}
	if in.Channel == "local" && in.Mode == "direct" && in.Directed && companion.IsLocalOwnerThread(in.Sender, in.Thread) && !in.Preview && !in.Surf && !in.ReportOnly {
		// A switched-off application is not at home: its memory, contacts and
		// group tools are not attached at all. The catalog still lists it as
		// off so the companion remembers that the home has it.
		tools.creatorApp = creatorScope(in)
		tools.files.turn = tools
		scoped := *access
		scoped.appID = tools.creatorApp
		tools.access, tools.files.access = &scoped, &scoped
		if record, readErr := h.home.identity.Read(); readErr == nil && record.LocalOwner != nil && record.LocalOwner.HomeAccess {
			tools.homeRevision = record.LocalOwner.Revision
		}
		// The legacy process registry is keyed by owner only. Never expose its
		// jobs, output or writable home mount to a narrower application turn.
		if tools.creatorApp != "" {
			tools.process, tools.python, tools.processError = nil, "", nil
		} else if process != nil {
			perTurn := *process
			perTurn.access = &scoped
			perTurn.authority = h.grants
			perTurn.permissions = tools.grants
			perTurn.homeRevision = tools.homeRevision
			tools.process = &perTurn
		}
		if tools.creatorApp == "" && h.wechat != nil && !h.wechat.appPower().off() {
			tools.wechat = h.wechat
		}
		tools.observations = h.observations
		tools.publications = h
		tools.projectTools = h.projectTools
		tools.requestTime, _ = time.Parse(time.RFC3339Nano, in.MessageTime)
		tools.catalog = h.homeCatalogFor(tools.creatorApp)
		// Discoverability follows the home, not the wording. An attached
		// application stays queryable even when the owner says "短视频那边",
		// which no keyword list can cover; the tool itself still checks the
		// registration, the switch state and the owner's grants on every call.
		tools.douyinMemoryRequested = tools.allowsApplication(douyinapp.ID)
	}
	return tools
}

func (t *localToolSet) ValidateGenerationSources(ctx context.Context) error {
	if t.modelGuard != nil {
		if err := t.modelGuard(ctx); err != nil {
			return err
		}
	}
	if t.creatorApp != "" && !t.allowsApplication(t.creatorApp) {
		return apphost.ErrObservationForbidden
	}
	for id, original := range t.appRoles {
		if !t.allowsApplication(id) {
			return apphost.ErrObservationForbidden
		}
		current, err := (localAppPersonaStore{dir: t.publications.home.dataDir}).View(id)
		if err != nil || current != original {
			return apphost.ErrObservationForbidden
		}
	}
	for _, check := range t.mediaChecks {
		if err := check(ctx); err != nil {
			return err
		}
	}
	if err := t.readers.validate(ctx); err != nil {
		return err
	}
	for _, proof := range t.audioEvidence {
		if !proof.current(ctx, t) {
			return errAudioAccess
		}
	}
	if t.comfyEvidence != nil {
		if err := t.comfyEvidence.check(ctx, t); err != nil {
			return err
		}
	}
	if t.process != nil && t.process.outputGrant != nil {
		if !t.processAvailable(ctx) || t.checkDirectory(ctx, *t.process.outputGrant) != nil {
			return errDirectoryDenied
		}
	}
	if err := t.validateNativeProject(ctx); err != nil {
		return err
	}
	if t.fileEvidence != nil {
		if err := t.checkDirectory(ctx, *t.fileEvidence); err != nil {
			return err
		}
	}
	if err := t.checkSourceEvidence(ctx); err != nil {
		return err
	}
	if err := t.checkMemoryLink(ctx); err != nil {
		return err
	}
	if err := t.checkWechatMemoryResults(ctx); err != nil {
		return err
	}
	if err := t.checkDouyinMemoryResults(ctx); err != nil {
		return err
	}
	for _, proof := range t.noticeReads {
		if err := t.checkNoticeProof(ctx, proof); err != nil {
			return err
		}
	}
	if err := t.checkDouyinRoundContextProofs(ctx); err != nil {
		return err
	}
	if err := t.checkDouyinVideoCheckProofs(ctx); err != nil {
		return err
	}
	return nil
}

func (t *localToolSet) List(ctx context.Context) (tools []mcptools.Tool, err error) {
	defer func() {
		if err == nil && t.projectTools != nil && t.access != nil {
			t.projectTools.calls.observe(t.access.fishID, tools)
		}
	}()
	return t.listLocal(ctx)
}
func (t *localToolSet) listLocal(ctx context.Context) ([]mcptools.Tool, error) {
	if err := t.ValidateGenerationSources(ctx); err != nil {
		return nil, err
	}
	if t.continuationGuard != nil {
		if err := t.continuationGuard(ctx); err != nil {
			return nil, err
		}
	}
	if len(t.douyinMemoryProofs) > 0 {
		memoryTools, err := t.memory.List(ctx)
		return append(memoryTools, localWechatMemorySchema()), err
	}
	if t.publicUseOnly {
		if t.projectTools == nil || t.run == nil || !t.run.Tracked {
			return nil, nil
		}
		// Only this read-only model directory still uses the local owner view.
		// Execution and document inputs have application-owned source, task and
		// delivery adapters; exposing their local-chat names here would bind a
		// WeChat request to an unrelated local conversation.
		if !t.grants.Media {
			return nil, nil
		}
		return slices.DeleteFunc(t.localTTSTools(ctx), func(tool mcptools.Tool) bool { return tool.Name != localTTSVoicesTool }), nil
	}
	all := []mcptools.Tool{}
	if t.projectTools != nil && !t.inspectOnly {
		all = append(all, stationLifecycleTools()...)
	}
	all = append(all, t.readers.tools(ctx)...)
	all = append(all, t.localExternalHTTPTools(ctx)...)
	all = append(all, t.localExternalTaskTools(ctx)...)
	all = append(all, t.localExternalMCPTools(ctx)...)
	all = append(all, t.applicationTools(ctx)...)
	if t.publications != nil && t.run != nil && t.run.Tracked && t.grants.Files && !t.publicUseOnly {
		all = append(all, homeAttachmentTool())
	}
	wechatOn := t.wechat != nil && !t.wechat.appPower().off()
	if wechatOn && t.wechat.hasContactGrant() {
		all = append(all, wechatapp.StationContactsTool())
	}
	if (wechatOn || t.douyinMemoryRequested && t.allowsApplication(douyinapp.ID)) && t.run != nil && t.run.Tracked {
		all = append(all, localWechatMemorySchema())
	}
	if wechatOn && t.run != nil && t.run.Tracked && len(t.wechat.stationMuteTargets(t.requestTime)) > 0 {
		all = append(all, wechatapp.StationGroupMuteTool())
	}
	if t.access.home.artifacts != nil && t.run != nil {
		all = append(all, mcptools.NewTool(localArtifactPublishTool, "把家目录中已完成的文件登记为不可变成品快照。path 为家目录相对路径，宿主自动计算并返回实际 SHA-256；已知哈希时可选 expected_sha256 核对指定版本，无需仅为登记另起进程算哈希。返回 artifact_id，不会向应用发送。", `{"type":"object","properties":{"path":{"type":"string"},"expected_sha256":{"type":"string","minLength":64,"maxLength":64}},"required":["path"],"additionalProperties":false}`))
		if t.allowsApplication(douyinapp.ID) {
			all = append(all, localDouyinVideoCheckTool())
		}
	}
	// Execution and generation only appear after the owner hands them over.
	if t.grants.Documents {
		all = append(all, t.localDocumentTools(ctx)...)
	}
	if t.grants.Media {
		all = append(all, t.localAudioTools(ctx)...)
		all = append(all, t.localRVCTools(ctx)...)
		all = append(all, t.localComfyTools(ctx)...)
		all = append(all, t.localYuETools(ctx)...)
		all = append(all, t.localTTSTools(ctx)...)
		all = append(all, t.localAudioCppTools(ctx)...)
	} else if t.projectTools != nil && t.projectTools.comfy != nil && t.access != nil && t.run != nil && t.run.Tracked {
		// A withdrawn media grant stops new work, but the original owner must
		// still be able to query or cancel a previously started ComfyUI job.
		if grant, err := t.access.resolve(); err == nil {
			if host, err := t.projectTools.forFish(grant.FishID); err == nil {
				if _, err := installedLocalProject(ctx, host, localProjectOperation{pkg: localComfyPackage, capability: localComfyCapability}); err == nil {
					all = append(all, localComfyJobToolSpec())
				}
			}
		}
	}
	var failures error
	accesses := []companion.ToolAccess{t.memory}
	if grant, err := t.fileGrant(ctx); err == nil {
		if t.canCheckout(ctx, grant, localAppCheckoutName) {
			all = append(all, localAppCheckoutTool())
		}
		if t.canCheckout(ctx, grant, localCheckoutName) {
			all = append(all, localCheckoutTool())
		}
		all = append(all, t.nativeProjectTools(ctx)...)
		accesses = append(accesses, t.files)
	}
	if t.processAvailable(ctx) {
		accesses = append(accesses, t.process)
	}
	for _, access := range accesses {
		tools, err := access.List(ctx)
		if t.run != nil && access == t.process && len(tools) > 0 {
			tools[0].Description = "在大肥鱼家目录中启动、查看或取消 Windows 隔离进程。启动只接受绝对 exe 路径与 argv。聊天宿主按原请求和实际命令绑定启动编号，旧参数 request_key 可省略。跨请求查看或取消旧程序请用已有 id。list 和 cancel 仅返回状态。status 仅在启动时的家目录和工具授权仍有效时包含输出，read 需要原授权。"
		}
		all = append(all, tools...)
		failures = errors.Join(failures, err)
	}
	return all, errors.Join(failures, t.processError)
}

func (t *localToolSet) Call(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	started := time.Now()
	out, err := t.dispatchLocal(ctx, name, raw)
	if t.projectTools != nil && t.access != nil {
		t.projectTools.calls.record(t.access.fishID, t.creatorApp, name, time.Since(started), len(out), err)
	}
	return out, err
}

func (t *localToolSet) dispatchLocal(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if t.publicUseOnly && (name == localExternalHTTPList || name == localExternalHTTPCall || name == localExternalTaskList || name == localExternalTaskCall ||
		name == localExternalMCPServers || name == localExternalMCPList || name == localExternalMCPCall) {
		return "", errors.New("外部工具微信应用入口须由应用工作台处理")
	}
	if t.publicUseOnly && (name == localRVCVoicesTool || name == localRVCStartTool || name == localRVCJobTool) {
		return "", errors.New("RVC 微信应用入口须由应用工作台处理")
	}
	if t.publicUseOnly && strings.HasPrefix(name, "station_tool_") {
		return "", errors.New("公共工具的安装、配置和启停由工作站管理")
	}
	if t.publicUseOnly && name != localTTSVoicesTool {
		return "", errors.New("本轮未授权本机媒体生成和管理，仅可查询获准声线")
	}
	if err := t.ValidateGenerationSources(ctx); err != nil {
		return "", err
	}
	if t.continuationGuard != nil {
		if err := t.continuationGuard(ctx); err != nil {
			return "", err
		}
	}
	if len(t.douyinMemoryProofs) > 0 && name != localWechatMemoryTool {
		switch name {
		case "memory_search", "memory_read":
			return t.callLocalMemory(ctx, name, raw)
		default:
			return "", apphost.ErrObservationForbidden
		}
	}
	if name == nativeExternalName || name == nativeComfyName || name == nativeMusicName || name == nativeWebName || name == nativeShareName {
		return t.readers.call(ctx, name, raw)
	}
	if name == nativeChangeName || name == nativeTaskName || name == nativeRunName {
		return t.callNativeChange(ctx, name, raw)
	}
	if name == nativeAudioName || name == nativeDocumentOutputName {
		return t.callWorkspaceProduct(ctx, name, raw)
	}
	if name == nativeMediaName {
		return t.callWorkspaceMedia(ctx, raw)
	}
	if name == nativeRVCName || name == nativeVoiceName || name == nativeSpeechName || name == nativeTranscriptName {
		return t.callWorkspaceNativeAudio(ctx, name, raw)
	}
	if name == nativeDocumentName {
		return t.callWorkspaceDocument(ctx, raw)
	}
	if name == nativeQueryName {
		return t.callNativeProject(ctx, raw)
	}
	if strings.HasPrefix(name, "station_tool_") {
		return t.callStationLifecycle(ctx, name, raw)
	}
	if name == localExternalHTTPList || name == localExternalHTTPCall {
		return t.callLocalExternalHTTP(ctx, name, raw)
	}
	if name == localExternalTaskList || name == localExternalTaskCall {
		return t.callLocalExternalTask(ctx, name, raw)
	}
	if name == localExternalMCPServers || name == localExternalMCPList || name == localExternalMCPCall {
		return t.callLocalExternalMCP(ctx, name, raw)
	}
	if name == localFollowupToolName {
		return t.callFollowup(ctx, raw)
	}
	if name == localStationOverviewTool {
		return t.callStationOverview(ctx, raw)
	}
	if name == localWechatMemoryTool {
		result, err := t.callAppMemory(ctx, raw)
		if err != nil {
			return "", err
		}
		// Persist versions before releasing private results to the model. A
		// restarted task must not rely on the transient tool object's proofs.
		if err := t.persistMemoryEvidence(ctx); err != nil {
			return "", err
		}
		if err := t.checkAppObservations(ctx); err != nil {
			return "", err
		}
		return result, nil
	}
	if name == localLiveToolName {
		if t.creatorApp != "" || t.publicUseOnly {
			return "", apphost.ErrLiveDenied
		}
		return t.callLive(ctx, raw)
	}
	if name == localInteractionToolName {
		return t.callInteraction(ctx, raw)
	}
	if name == localInboxToolName {
		return t.callInbox(ctx, raw)
	}
	if name == localChatAttachmentTool && !t.publicUseOnly && t.publications != nil {
		return t.readHomeAttachment(ctx, raw)
	}
	if name == localDouyinRoundsToolName {
		return t.callDouyinRounds(ctx, raw)
	}
	if name == localDouyinNoticeReplyToolName {
		return t.callDouyinNoticeReply(ctx, raw)
	}
	if name == localPublicationToolName {
		return t.callPublication(ctx, raw)
	}
	if name == localAppObservationToolName {
		return t.callAppObservation(ctx, raw)
	}
	if name == wechatapp.StationContactsToolName {
		return t.readWechatContacts(ctx, raw)
	}
	if name == wechatapp.StationGroupMuteToolName {
		return t.localWechatGroupMute(ctx, raw)
	}
	if documentToolCapability(name) != "" || name == "project_document_memory" {
		if !t.grants.Documents || !t.currentDirectoryCaller(ctx) {
			return "", errDirectoryDenied
		}
	}
	if name == localDocumentToolName {
		return t.createLocalDocument(ctx, raw)
	}
	if name == "project_document_memory" {
		return t.documentMemory(ctx, raw)
	}
	if name == localDocumentInspectTool || name == localDocumentExportTool || name == localDocumentReviseTool || name == localDocumentVerifyTool {
		return t.useLocalDocumentArtifact(ctx, name, raw)
	}
	if name == localAudioToolName {
		return t.prepareLocalAudio(ctx, raw)
	}
	switch name {
	case localRVCVoicesTool, localRVCStartTool, localRVCJobTool:
		return t.callLocalRVC(ctx, name, raw)
	case localComfyListTool, localComfyModelsTool, localComfyFilesTool, localComfyRegisterTool, localComfyStartTool:
		if t.publicUseOnly || !t.grants.Media {
			return "", errors.New("本轮未授权本机媒体工具")
		}
		return t.callLocalComfy(ctx, name, raw)
	case localComfyJobTool:
		if t.publicUseOnly {
			return "", errors.New("应用工作台不能操作本机 ComfyUI 任务")
		}
		return t.callLocalComfy(ctx, name, raw)
	case localYuEStartTool, localYuEJobTool:
		return t.callLocalYuE(ctx, name, raw)
	case localTTSVoicesTool, localTTSStartTool, localTTSJobTool:
		return t.callLocalTTS(ctx, name, raw)
	case localAudioCppModelsTool, localAudioCppSynthesizeTool, localAudioCppTranscribeTool:
		return t.callLocalAudioCpp(ctx, name, raw)
	}
	if name == localArtifactPublishTool {
		return t.publishCheckpointed(ctx, raw)
	}
	if name == localDouyinVideoCheckToolName {
		if !t.allowsApplication(douyinapp.ID) {
			return "", apphost.ErrObservationForbidden
		}
		return t.callDouyinVideoCheck(ctx, raw)
	}
	if strings.HasPrefix(name, "memory_") {
		return t.callLocalMemory(ctx, name, raw)
	}
	if name == localProcessTool {
		if !t.processAvailable(ctx) {
			return "", errDirectoryDenied
		}
		var in localProcessInput
		if err := strictLocalMemoryDecode(raw, &in); err != nil {
			return "", errors.New("本机程序参数无效")
		}
		if in.Action == "start" {
			grant, err := t.fileGrant(ctx)
			if err != nil {
				return "", err
			}
			if t.run != nil {
				return t.startCheckpointed(ctx, in, grant)
			}
			if t.inspectOnly {
				return "", errDirectoryDenied
			}
			return t.process.start(ctx, in, grant)
		}
		return t.process.Call(ctx, name, raw)
	}
	grant, err := t.fileGrant(ctx)
	if err != nil {
		return "", err
	}
	var result string
	if name == localCheckoutName || name == localAppCheckoutName {
		result, err = t.checkoutSource(ctx, grant, name, raw)
	} else if (name == "server_write" || name == "server_edit") && t.run != nil {
		result, err = t.writeCheckpointed(ctx, name, raw, grant)
	} else {
		if t.inspectOnly && (name == "server_write" || name == "server_edit") {
			return "", errDirectoryDenied
		}
		result, err = t.files.callGranted(ctx, name, raw, grant)
	}
	if err != nil {
		return "", err
	}
	if err = t.checkDirectory(ctx, grant); err != nil {
		return "", err
	}
	t.fileEvidence = &grant
	if name == "server_status" {
		if err = t.checkSourceEvidence(ctx); err != nil {
			return "", err
		}
	}
	return result, nil
}

func (t *localToolSet) AgentContext(ctx context.Context) string {
	if ctx.Err() != nil {
		return ""
	}
	grant, err := t.fileGrant(ctx)
	var data map[string]any
	if err != nil {
		data = map[string]any{"kind": "local_workspace", "authorized": false, "note": "家目录操作已暂停或尚未授权；文字聊天和本机对话读取仍可用。"}
	} else {
		data = map[string]any{"kind": "local_workspace", "authorized": true, "home": grant.Directory, "tool_directory": "Project Tools", "note": "先用 server_status 确认授权目录和各项操作。只在工作区写入，installed_tool 是只读安装包，允许 checkout 时可按 plugin_id 和 package_digest 建立开发副本。application_package 的应用内工具见 application_adapter，允许复制时用 project_checkout_app，副本不代表运行版本。先按需发现准确工具schema；只有实际进程结果能证明程序已运行成功。指定Python仅在运行器已配置时可用；无应用接入，不代表具有平台外发能力。"}
		// Publish only host-selected, present command dependencies. Without this
		// small index the model has to guess executable locations, which produces
		// avoidable denied launches before it can write its own processing tool.
		if t.canStart(ctx, grant) {
			if info, err := os.Lstat(t.python); err == nil && info.Mode().IsRegular() {
				data["python_executable"] = t.python
			}
			programs := map[string]string{}
			for _, root := range stationruntime.PackagedCommandRuntimeRoots(t.process.cfg) {
				for _, name := range []string{"ffmpeg", "ffprobe"} {
					for _, relative := range []string{name + ".exe", filepath.Join("bin", name+".exe")} {
						path := filepath.Join(root, relative)
						if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
							programs[name] = path
							break
						}
					}
				}
			}
			if len(programs) > 0 {
				data["media_executables"] = programs
			}
		}
	}
	if t.catalog != nil {
		// Names and switch state only. Application content still requires an
		// on-demand app_memory lookup inside its own authorized scope.
		data["home_apps"] = t.catalog
	}
	if err == nil && t.run != nil && t.inspectOnly && t.run.CheckSource(ctx) == nil {
		const preview = 8
		ops := t.run.Operations
		items := make([]map[string]any, 0, min(preview, len(ops)))
		for _, op := range ops[max(0, len(ops)-preview):] {
			items = append(items, t.checkpointView(op, grant))
		}
		data["tool_recovery"] = map[string]any{
			"total": len(ops), "recent": items,
			"note": "正在续办原请求。先核对已有文件或按程序 id 查询、取消。结果未确认时如实说明；新增写入和启动需要主人发起新请求。",
		}
	}
	encoded, _ := json.Marshal(data)
	return string(encoded)
}
