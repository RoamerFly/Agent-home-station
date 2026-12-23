package station

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/identity"
	"wechat-bot/internal/stationruntime"
	"wechat-bot/internal/websession"
)

type localChatService struct {
	// Opt-in reserved for legacy protocol fixtures. No desktop setting enables submission.
	legacySubmission bool
	creator          *creatorAutomation
	home             *localHomeService
	models           *localModelStore
	mu               sync.Mutex
	turn             sync.Mutex
	busy             atomic.Bool
	store            *companion.Store
	fishID           string
	ownerID          string
	closed           bool
	stopping         atomic.Bool
	closeOnce        sync.Once
	closeDone        chan struct{}
	closeErr         error
	ctx              context.Context
	cancel           context.CancelFunc
	windows          *agenthost.WindowsConfig
	processes        *localProcessTools
	agentTools       *localAgentToolService
	projectTools     *localProjectTools
	wechat           *stationWechat
	observations     *apphost.Observer
	applications     apphost.Registry
	// The output registration belongs to the host and cannot be set by a
	// browser request or connected account.
	live         *apphost.LiveController
	liveFish     string
	liveOutput   apphost.LiveOutput
	liveSource   apphost.LiveSourceOutput
	liveEncoder  string
	liveRunDone  chan struct{}
	livePrograms *localLivePrograms
	obsInstallMu sync.Mutex
	// Test transport only; production uses the pinned offline installer.
	obsInstaller func(context.Context, string, string, string) error
	// liveStopDone is created only when shutdown has claimed an existing live
	// controller. It lets Close wait for the same bounded stop operation rather
	// than issue a second remote stop while the first is in flight.
	liveStopOnce sync.Once
	liveStopDone chan struct{}
	liveStopErr  error
	// Tests replace only the model transport, retaining the normal engine,
	// source handling, SQLite and HTTP boundary.
	modelFactory func() (companion.LanguageModel, error)
	followups    *localTaskFollowupWorker
	surfActions  *localSurfActionWorker
	// grants holds the owner's general-capability consents. It is read on every
	// turn so a withdrawal applies to the next message without a restart.
	grants *localToolGrantsStore
}

func newLocalChatService(home *localHomeService) *localChatService {
	ctx, cancel := context.WithCancel(context.Background())
	toolOptions := stationruntime.PackagedToolOptions()
	if home.toolPackages != "" {
		toolOptions.CatalogDirectory = filepath.Clean(home.toolPackages)
	}
	toolOptions.DocumentRuntimeRoot = portableDocumentRoot(home.toolPackages, home.root, toolOptions.DocumentRuntimeRoot)
	models := newLocalModelStore(home.dataDir)
	models.personaPath = sharedPersonaDocumentPath(home.dataDir)
	h := &localChatService{home: home, models: models, grants: newLocalToolGrantsStore(home.dataDir), ctx: ctx, cancel: cancel,
		closeDone:    make(chan struct{}),
		livePrograms: &localLivePrograms{home: home},
		projectTools: &localProjectTools{
			home: home, options: toolOptions,
			rvc: newLocalRVCService(home.dataDir, home.root, home.toolPackages), comfy: newLocalComfyService(home.dataDir, home.root, home.toolPackages),
			yue:   newLocalYuEService(home.dataDir, home.root, home.toolPackages),
			tts:   newLocalTTSBackend(home.dataDir, home.root, home.toolPackages),
			audio: newLocalAudioCppService(home.dataDir, home.root, home.toolPackages),
		}}
	if speech, ok := h.projectTools.tts.(*localTTSService); ok {
		speech.lifetime = ctx
	}
	h.projectTools.grants = h.grants
	h.projectTools.conversation = h.conversation
	h.followups = &localTaskFollowupWorker{service: h, wake: make(chan struct{}, 1), done: make(chan struct{})}
	h.surfActions = newLocalSurfActionWorker(h)
	return h
}

func (h *localChatService) BeginShutdown() {
	if h == nil {
		return
	}
	h.stopping.Store(true)
	// Live shutdown has to begin before a chat turn is drained: an in-flight
	// model must never keep an owned output running. The bounded stop continues
	// independently of the HTTP request that initiated desktop shutdown.
	h.closeLiveAsync()
	if h.projectTools != nil {
		h.projectTools.obs.close()
	}
	// Cancel is idempotent. It is intentionally outside turn/mu: Close must
	// be able to interrupt the model that currently owns turn before waiting
	// to close SQLite or process records.
	if h.cancel != nil {
		h.cancel()
	}
	h.mu.Lock()
	processes := h.processes
	h.mu.Unlock()
	// Do not wait for child process bookkeeping here. Jobs closes admission and
	// cancels existing child contexts while holding its own registry mutex.
	if processes != nil {
		processes.BeginShutdown()
	}
	if h.agentTools != nil {
		h.agentTools.beginShutdown()
	}
}

func (h *localChatService) closeLiveAsync() {
	if h == nil {
		return
	}
	h.mu.Lock()
	live, liveRunDone := h.live, h.liveRunDone
	h.mu.Unlock()
	if live == nil {
		return
	}
	// Seal admission synchronously before the background stop owns any provider
	// work. A shutdown racing a browser Start must not create a new session.
	live.BeginShutdown()
	h.liveStopOnce.Do(func() {
		done := make(chan struct{})
		h.mu.Lock()
		h.liveStopDone = done
		h.mu.Unlock()
		go func() {
			// BeginShutdown cancels the recovery loop. Let it release the
			// shared ledger before reconciling the final state.
			if liveRunDone != nil {
				<-liveRunDone
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err := live.Close(ctx)
			cancel()
			h.mu.Lock()
			h.liveStopErr = err
			close(done)
			h.mu.Unlock()
		}()
	})
}

func (h *localChatService) CloseContext(ctx context.Context) error {
	if h == nil {
		return nil
	}
	h.BeginShutdown()
	// Teardown runs once in its own goroutine so every caller observes the same
	// completion signal instead of racing a second sync.Once evaluation.
	h.closeOnce.Do(func() { go h.closeOwnedResources() })
	select {
	case <-h.closeDone:
		h.mu.Lock()
		err := h.closeErr
		h.mu.Unlock()
		return err
	case <-ctx.Done():
		return fmt.Errorf("本机服务停止超过等待时限: %w", ctx.Err())
	}
}

// closeOwnedResources performs the one-time teardown and records every cause
// under the service mutex. A caller that times out leaves this running; a later
// caller waits on closeDone instead of assuming the work already finished.
func (h *localChatService) closeOwnedResources() {
	defer close(h.closeDone)
	// An active chat owns turn. Its context was cancelled above, so this wait
	// cannot keep a desktop stop blocked on a provider timeout.
	h.turn.Lock()
	defer h.turn.Unlock()
	h.mu.Lock()
	h.closed = true
	processes, store, liveStopDone := h.processes, h.store, h.liveStopDone
	h.mu.Unlock()
	var failures []error
	// beginShutdown starts this before waiting for turn. The shared wait avoids
	// racing two StopLive calls against the same durable session.
	if liveStopDone != nil {
		// Do not let an outer desktop timeout close SQLite while the bounded
		// live stop is still persisting its final state. The outer caller
		// regains control through its own select; this closer keeps ordering.
		<-liveStopDone
		h.mu.Lock()
		failures = append(failures, h.liveStopErr)
		h.mu.Unlock()
	}
	// Jobs owns cancellation and waits for the isolated child result before its
	// durable record is closed. Do not replay any interrupted request.
	if processes != nil {
		failures = append(failures, processes.Close())
	}
	if h.agentTools != nil {
		h.agentTools.close()
	}
	if h.projectTools != nil {
		if h.surfActions != nil && h.surfActions.started.Load() {
			<-h.surfActions.done
		}
		failures = append(failures, h.projectTools.close())
	}
	if store != nil {
		if h.followups != nil && h.followups.started.Load() {
			<-h.followups.done
		}
		failures = append(failures, store.Close())
	}
	h.mu.Lock()
	h.closeErr = errors.Join(append([]error{h.closeErr}, failures...)...)
	h.mu.Unlock()
}

func (h *localChatService) conversation() (*companion.Store, companion.Input, error) {
	if h == nil || h.stopping.Load() {
		return nil, companion.Input{}, errors.New("本机服务正在停止")
	}
	record, err := h.home.identity.Read()
	if err != nil || record.LocalOwner == nil {
		return nil, companion.Input{}, errors.New("请先准备本机身份；身份损坏时请保留原文件")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, companion.Input{}, errors.New("本机服务正在停止")
	}
	if h.store == nil {
		store, err := companion.NewStore(filepath.Join(stationMemoryDir(h.home.dataDir), record.FishID))
		if err != nil {
			return nil, companion.Input{}, errors.New("本地聊天存储不可用，原记录保留")
		}
		h.store, h.fishID, h.ownerID = store, record.FishID, record.LocalOwner.ID
	}
	if h.fishID != record.FishID || h.ownerID != record.LocalOwner.ID {
		return nil, companion.Input{}, errors.New("本机身份已变化，请重启独立服务后继续")
	}
	return h.store, companion.Input{Channel: "local", Account: record.FishID, Thread: record.LocalOwner.ID, Sender: record.LocalOwner.ID, SenderName: "主人", SenderNameSource: "local_owner", Mode: "direct", Directed: true}, nil
}

// A foreground request belongs to the login that submitted it. Background
// continuations have their own persisted source and grant checks.
func (h *localChatService) protectChat(s *websession.Store, next func(http.ResponseWriter, *http.Request, func() bool)) http.HandlerFunc {
	return s.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		initial, err := h.home.applicationOwner()
		if err != nil {
			websession.Fail(w, 409, "请先准备本机身份")
			return
		}
		active := func() bool {
			if h.stopping.Load() || r.Context().Err() != nil {
				return false
			}
			if _, _, ok := s.Lookup(r); !ok {
				return false
			}
			current, err := h.home.applicationOwner()
			return err == nil && current == initial
		}
		next(w, r, active)
	})
}

func (h *localChatService) routes(s *websession.Store, mux *http.ServeMux) {
	h.projectTaskRoutes(s, mux)
	mux.HandleFunc("GET /api/local/chat", h.protectChat(s, h.history))
	mux.HandleFunc("POST /api/local/chat/clear", h.protectChat(s, h.clearHistory))
	mux.HandleFunc("POST /api/local/chat/compress", h.protectChat(s, h.compressHistory))
	mux.HandleFunc("POST /api/local/chat/attachments", h.protectChat(s, h.uploadAttachment))
	mux.HandleFunc("GET /api/local/chat/attachments/{id}/{mode}", h.protectChat(s, h.serveAttachment))
	mux.HandleFunc("POST /api/local/project-tools/comfyui/action", s.Protect(h.comfyDirect))
	mux.HandleFunc("POST /api/local/project-tools/comfyui/input", s.Protect(h.comfyInputUpload))
	mux.HandleFunc("GET /api/local/memory/palace", s.Protect(h.memoryPalace))
	mux.HandleFunc("GET /api/local/memory/palace/sources", s.Protect(h.memoryPalaceSources))
	mux.HandleFunc("GET /api/local/memory/palace/{id}", s.Protect(h.memoryPalace))
	mux.HandleFunc("POST /api/local/chat", h.protectChat(s, h.send))
	mux.HandleFunc("GET /api/local/model", s.Protect(h.modelView))
	mux.HandleFunc("GET /api/local/model/models", h.modelChoices(s))
	balance := h.modelBalance(s, (*deepseek.Client).Balance)
	mux.HandleFunc("GET /api/local/model/balance", balance)
	mux.HandleFunc("GET /api/local/apps/{app}/model/balance", balance)
	mux.HandleFunc("GET /api/local/apps/{app}/model", h.applicationModelView(s))
	mux.HandleFunc("PUT /api/local/model", s.Protect(h.modelSave))
	h.personaDocumentRoutes(s, mux)
	h.toolGrantsRoutes(s, mux)
	h.appObservationRoutes(s, mux)
	h.publicationRoutes(s, mux)
	h.interactionRoutes(s, mux)
	h.liveRoutes(s, mux)
	h.localFollowupRoutes(s, mux)
}

func (h *localChatService) modelView(w http.ResponseWriter, r *http.Request) {
	view, err := h.models.View()
	if err != nil {
		websession.Fail(w, 409, "本机模型配置不可读，原文件保留")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	websession.Respond(w, 200, view)
}

func (h *localChatService) modelSave(w http.ResponseWriter, r *http.Request) {
	var in LocalModelInput
	if !websession.Decode(w, r, &in) {
		return
	}
	view, err := h.models.Save(in)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errLocalModelRevision) {
			status = http.StatusConflict
		}
		websession.Fail(w, status, err.Error())
		return
	}
	websession.Respond(w, 200, view)
}

func (h *localChatService) history(w http.ResponseWriter, r *http.Request, active func() bool) {
	app := r.URL.Query().Get("app_id")
	if app != "" && app != "douyin" && app != "bilibili" {
		websession.Fail(w, 400, "创作者工作台应用无效")
		return
	}
	store, in, err := h.conversation()
	if app != "" {
		in.Thread = companion.LocalCreatorThread(in.Sender, app)
	}
	if err != nil {
		websession.Fail(w, 409, err.Error())
		return
	}
	limit := 50
	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 100 {
			websession.Fail(w, 400, "每页可读取 1–100 条；更早记录可按游标续读")
			return
		}
	}
	page, err := store.LocalConversationPage(r.Context(), in, r.URL.Query().Get("cursor"), limit)
	if err != nil {
		websession.Fail(w, 409, "聊天记录或游标不可用，请从最新记录重新读取")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	pending, err := store.HasPendingLocalTaskFollowups(r.Context(), in)
	if err != nil {
		websession.Fail(w, 503, "后台任务状态不可读，请稍后刷新")
		return
	}
	// Candidate metadata only: listing history never opens an application
	// memory database. Actual authority is rechecked on explicit submission.
	links, seen := []string{}, map[string]bool{}
	for _, item := range page.Items {
		if item.Role != "assistant" || item.RequestID == "" || seen[item.RequestID] {
			continue
		}
		seen[item.RequestID] = true
		origin := in
		origin.TraceID = item.RequestID
		origin.Source, _ = store.LocalRequestSource(r.Context(), origin, item.RequestID)
		if proofs, err := h.requestMemoryEvidence(r.Context(), store, origin); err == nil && len(proofs) > 0 {
			links = append(links, item.RequestID)
		}
	}
	items := make([]localChatHistoryItem, 0, len(page.Items))
	for _, item := range page.Items {
		row := localChatHistoryItem{LocalConversationItem: item}
		if item.Role == "user" && item.RequestID != "" {
			row.Attachments = h.historyAttachments(in, item.RequestID)
		}
		items = append(items, row)
	}
	if !active() {
		websession.Fail(w, 409, "登录或主人身份已变化，请刷新后重试")
		return
	}
	websession.Respond(w, 200, map[string]any{"items": items, "next_cursor": page.NextCursor, "has_more": page.HasMore, "busy": h.busy.Load(), "background_pending": pending, "memory_link_requests": links})
}

func localConversationConfig(persona string) companion.Config {
	c := companion.Defaults()
	c.Enabled, c.Name, c.Persona = true, "大肥鱼", persona
	c.PersonaDocument = true
	c.Permissions = companion.Permissions{ReplyText: true, Remember: true}
	c.Context = companion.ContextDefaults()
	// Maintenance is not silently launched by a newly created local chat.
	// Original events remain on disk and older text can be read on demand.
	c.Context.AutoCompress = false
	c.MemoryDays = 365
	return c
}

func (h *localChatService) send(w http.ResponseWriter, r *http.Request, active func() bool) {
	if h == nil || h.stopping.Load() {
		websession.Fail(w, http.StatusServiceUnavailable, "本机服务正在停止，未启动新的聊天或工具")
		return
	}
	var request struct {
		RequestID         string                  `json:"request_id"`
		Text              string                  `json:"text"`
		AppID             string                  `json:"app_id"`
		Workbench         bool                    `json:"workbench"`
		ContinueRequestID string                  `json:"continue_request_id"`
		Attachments       []string                `json:"attachments"`
		ModelSelection    localChatModelSelection `json:"model_selection"`
	}
	if !websession.Decode(w, r, &request) {
		return
	}
	if !identity.ValidPathID(request.RequestID) || request.AppID != "" && request.AppID != "douyin" && request.AppID != "bilibili" || request.Workbench && (request.AppID == "" || request.ContinueRequestID != "") || request.ContinueRequestID != "" && (!identity.ValidPathID(request.ContinueRequestID) || request.ContinueRequestID == request.RequestID) || strings.TrimSpace(request.Text) == "" && len(request.Attachments) == 0 || !utf8.ValidString(request.Text) || len(request.Text) > 64<<10 || strings.ContainsRune(request.Text, 0) || len(request.Attachments) > 64 {
		websession.Fail(w, 400, "请提供稳定请求编号以及有效正文或附件；正文最多 65536 字节，单轮最多 64 个附件")
		return
	}
	if request.AppID != "" && !h.applicationEnabled(request.AppID) {
		websession.Fail(w, 409, "应用未登记或已暂停，仍可查看历史记录")
		return
	}
	seenAttachments := map[string]bool{}
	for _, id := range request.Attachments {
		if !localAttachmentID(id) || seenAttachments[id] {
			websession.Fail(w, 400, "附件编号无效或重复")
			return
		}
		seenAttachments[id] = true
	}
	if !h.tryForegroundTurn(r.Context()) {
		if r.Context().Err() != nil {
			websession.Fail(w, 409, "本次请求已取消")
		} else {
			websession.Fail(w, 409, "当前对话正在生成，请等待后查看记录；不会重复提交")
		}
		return
	}
	defer h.turn.Unlock()
	if h.stopping.Load() {
		websession.Fail(w, http.StatusServiceUnavailable, "本机服务正在停止，未启动新的聊天或工具")
		return
	}
	h.busy.Store(true)
	defer h.busy.Store(false)
	store, in, err := h.conversation()
	if err != nil {
		websession.Fail(w, 409, err.Error())
		return
	}
	if request.Workbench {
		in.Thread = companion.LocalCreatorThread(in.Sender, request.AppID)
	}
	if !active() {
		websession.Fail(w, 409, "登录或主人身份已变化，请刷新后重试")
		return
	}
	prior, err := store.LocalConversationRequest(r.Context(), in, request.RequestID)
	if err != nil {
		websession.Fail(w, 409, "该请求来源不可用或已被遗忘，请使用新请求继续")
		return
	}
	if prior != nil && prior.InputText != request.Text {
		websession.Fail(w, 409, "同一请求编号的正文已变化，请使用新的请求编号")
		return
	}
	// A retry may omit its parent. Replay the saved choice through both
	// manifest and evidence checks, including after an interrupted admission.
	if prior != nil && !request.Workbench && request.ContinueRequestID == "" {
		manifest, err := h.readRequestManifest(in, request.RequestID)
		if err != nil {
			websession.Fail(w, 409, err.Error())
			return
		}
		if manifest != nil {
			request.ContinueRequestID = manifest.ContinueRequestID
		}
	}
	media, err := h.bindRequestAttachments(in, request.RequestID, request.Text, request.ContinueRequestID, request.AppID, request.Attachments, request.ModelSelection, prior != nil)
	if err != nil {
		websession.Fail(w, 409, err.Error())
		return
	}
	if prior != nil && prior.Completed {
		in.TraceID, in.MessageTime = request.RequestID, prior.OccurredAt
		source, sourceErr := store.LocalRequestSource(r.Context(), in, request.RequestID)
		in.Source = source
		if request.ContinueRequestID != "" {
			link, err := h.readMemoryLink(r.Context(), store, in)
			if err != nil || link == nil || link.Request != request.ContinueRequestID {
				websession.Fail(w, 409, "同一请求编号不能更换关联，请新建请求")
				return
			}
		}
		if sourceErr != nil || h.checkRequestMemoryEvidence(r.Context(), store, in) != nil || !active() || request.AppID != "" && !h.applicationEnabled(request.AppID) {
			websession.Fail(w, 409, "原请求的跨来源资料或授权已变化，请使用新请求重新查询")
			return
		}
		websession.Respond(w, 200, map[string]any{"request_id": request.RequestID, "messages": prior.Messages, "status": "completed", "reused": true})
		return
	}
	in.Text, in.OriginalText, in.TraceID = request.Text, &request.Text, request.RequestID
	in.IncomingMedia = media
	in.MessageTime = time.Now().UTC().Format(time.RFC3339Nano)
	if prior != nil {
		in.MessageTime = prior.OccurredAt
	}
	in.Source = &companion.SourceRef{MessageID: request.RequestID}
	// Save the actual user request before consulting model settings. This uses
	// the normal event/source identity and makes an unavailable model a retryable
	// unfinished turn rather than a lost message or a second event stream.
	if err = store.Observe(in, localConversationConfig(""), time.Now().UTC()); err != nil {
		websession.Fail(w, 503, "原消息未能写入本地记录，请先刷新核对")
		return
	}
	run, err := store.OpenLocalToolRun(r.Context(), in, prior == nil)
	if err != nil {
		websession.Fail(w, 503, "工具检查点无法核验，未执行本轮工具")
		return
	}
	in.Source, _ = store.SourceForInput(in)
	if err := h.bindMemoryLink(r.Context(), store, in, run, request.ContinueRequestID, prior == nil); err != nil {
		websession.Fail(w, 409, "关联请求或资料授权已变化，请重新选择或主动查询")
		return
	}
	response, err := h.generateLocalTurn(r.Context(), store, in, run, "", active, request.ModelSelection)
	writeLocalTurnResponse(w, response, err)
}
