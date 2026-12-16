package admin

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"time"
	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
)

// Source repair is an authenticated management operation. It never submits a
// WeChat message or replays tasks; original events remain in the archive.
func (s *Server) sourceRepairRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/memory/{scope}/reconcile-native-source", s.memoryRoute(func(w http.ResponseWriter, r *http.Request) {
		m := s.manager
		m.op.Lock()
		defer m.op.Unlock()
		scope, err := m.memoryScope(r.PathValue("scope"))
		if err != nil {
			fail(w, 404, "会话不存在")
			return
		}
		m.mu.Lock()
		stopped := m.status.State == "disabled"
		m.mu.Unlock()
		if !stopped {
			fail(w, 409, "请先暂停Agent，避免修复来源时使用旧上下文")
			return
		}
		var in struct {
			MessageID string `json:"message_id"`
		}
		if !decode(w, r, &in) {
			return
		}
		message, err := m.native.Message(r.Context(), in.MessageID)
		if err != nil || message.ID == "" || message.ID != in.MessageID || message.AccountID != scope.Account || message.AccountID != m.native.Account() || message.ThreadID != scope.Thread || message.Direction != "incoming" || message.ServerID == "" {
			fail(w, 400, "无法核验该会话的原生来源")
			return
		}
		lookup := companion.Input{Channel: "wechat", Account: scope.Account, Thread: scope.Thread, Sender: message.SenderID, TraceID: message.ID, MessageTime: message.CreatedAt, Source: &companion.SourceRef{InstanceID: m.memory.SourceInstanceID(), MessageID: message.ID, ServerID: message.ServerID}}
		ref, valid := m.memory.SourceForInput(lookup)
		changed := false
		if !valid {
			ref, changed, err = m.memory.ReconcileLegacySource(r.Context(), lookup)
			valid = changed
		}
		if err == nil && !valid {
			var canImport bool
			canImport, err = m.memory.CanImportUnboundNative(r.Context(), lookup)
			if err == nil && canImport && m.Config().Companion.Permissions.Remember {
				// Fresh native text gets its own durable dataset identity; the
				// legacy original is retained and is never used as replacement text.
				body := message.Body
				lookup.Text = body
				lookup.OriginalText = &body
				lookup.Source.MessageType = message.Type
				lookup.Source.Integrity = "verified_import"
				kind := map[int]string{49: "share", 43: "video", 34: "voice", 3: "image"}[message.Type]
				if kind != "" {
					lookup.IncomingMedia = []companion.IncomingMediaRef{{Kind: kind, UploaderID: message.SenderID, ObservationState: "pending", ObservationVersion: 1}}
				}
				err = m.memory.Observe(lookup, m.Config().Companion, time.Now())
				if err == nil {
					ref, valid = m.memory.SourceForInput(lookup)
					changed = valid
				}
			}
		}
		if err != nil || !valid {
			fail(w, 409, "未找到可安全恢复的来源；人工隔离、遗忘或同一数据集内的真实冲突不会解除")
			return
		}
		if changed {
			m.record(bot.Record{Event: "source_identity_reconciled", Category: "system", ThreadID: scope.Thread, MessageID: message.ID, Reason: "native_identity_verified_legacy_collision", Status: "completed", Origin: "admin"})
		}
		respond(w, 200, map[string]any{"source": ref, "changed": changed, "originals_preserved": true, "wechat_sends": 0})
	}))
	mux.HandleFunc("POST /api/memory/{scope}/restore-conflict", s.memoryRoute(s.restoreReviewedConflict))
	mux.HandleFunc("GET /api/memory/{scope}/source-conflicts", s.memoryRoute(func(w http.ResponseWriter, r *http.Request) {
		m := s.manager
		scope := r.PathValue("scope")
		if _, err := m.roleScope(r.Context(), scope); err != nil {
			fail(w, 404, "会话不存在")
			return
		}
		limit := 250
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, e := strconv.Atoi(raw)
			if e != nil || n < 1 {
				fail(w, 400, "核查条数无效")
				return
			}
			limit = n
		}
		view := m.roleMemory(r.Context())
		page, err := view.store.ReviewScopeSources(r.Context(), scope, r.URL.Query().Get("after"), limit)
		if err != nil || view.token != m.desktopRoundScope() {
			fail(w, 409, "核查记录已变化，请重新打开会话")
			return
		}
		for i := range page.Items {
			page.Items[i].Scope = view.publicID(scope)
		}
		respond(w, 200, page)
	}))
	mux.HandleFunc("GET /api/memory/{scope}/relationship-correction", s.memoryRoute(func(w http.ResponseWriter, r *http.Request) {
		m := s.manager
		sc, err := m.roleScope(r.Context(), r.PathValue("scope"))
		if err != nil {
			fail(w, 404, "会话不存在")
			return
		}
		owners := []string{}
		for _, id := range m.agent.config().OwnerIDs {
			p := &permittedTools{manager: m, trace: companion.Input{Account: sc.Account, Thread: sc.Thread, Sender: id}}
			if p.privileged() {
				owners = append(owners, id)
			}
		}
		respond(w, 200, map[string]any{"owners": owners})
	}))
	mux.HandleFunc("POST /api/memory/{scope}/source-conflicts", s.memoryRoute(func(w http.ResponseWriter, r *http.Request) {
		m := s.manager
		m.op.Lock()
		defer m.op.Unlock()
		scope := r.PathValue("scope")
		view := m.roleMemory(r.Context())
		if view.token != m.desktopRoundScope() {
			fail(w, 409, "记忆来源已切换，请刷新会话列表")
			return
		}
		if _, err := m.roleScope(r.Context(), scope); err != nil {
			fail(w, 404, "会话不存在")
			return
		}
		m.mu.Lock()
		stopped := m.status.State == "disabled"
		m.mu.Unlock()
		if !stopped {
			fail(w, 409, "请先暂停 Agent，再处理来源冲突")
			return
		}
		var in struct {
			Items []companion.SourceAudit `json:"items"`
		}
		if !decode(w, r, &in) {
			return
		}
		if len(in.Items) == 0 {
			fail(w, 400, "请选择已核对的来源")
			return
		}
		for i, item := range in.Items {
			if item.Scope != view.publicID(scope) {
				fail(w, 403, "来源不属于当前会话")
				return
			}
			in.Items[i].Scope = scope
		}
		if err := view.store.QuarantineAuditedSources(r.Context(), in.Items); err != nil {
			fail(w, 409, "来源已更新，未执行隔离，请重新核对")
			return
		}
		respond(w, 200, map[string]any{"state": "quarantined", "count": len(in.Items), "originals_preserved": true, "wechat_sends": 0})
	}))
	mux.HandleFunc("POST /api/memory/{scope}/relationship-correction", s.memoryRoute(func(w http.ResponseWriter, r *http.Request) {
		m := s.manager
		m.op.Lock()
		defer m.op.Unlock()
		view := m.roleMemory(r.Context())
		if view.token != m.desktopRoundScope() {
			fail(w, 409, "记忆来源已切换，请刷新会话列表")
			return
		}
		scope, err := m.roleScope(r.Context(), r.PathValue("scope"))
		if err != nil {
			fail(w, 404, "会话不存在")
			return
		}
		var in struct {
			Requester        string                      `json:"requester"`
			OriginalID       string                      `json:"original_event_id"`
			ExpectedRevision int                         `json:"expected_revision"`
			Detail           string                      `json:"detail"`
			Assertions       []companion.MemoryAssertion `json:"assertions"`
		}
		if !decode(w, r, &in) {
			return
		}
		p := &permittedTools{manager: m, trace: companion.Input{Account: m.native.Account(), Thread: scope.Thread, Sender: in.Requester}}
		if !p.privileged() {
			fail(w, 403, "需要选择本账号已验证的主人")
			return
		}
		entry, err := view.store.SaveSourcedAdminCorrection(r.Context(), scope.ID, in.Requester, in.OriginalID, in.ExpectedRevision, in.Detail, in.Assertions)
		if err != nil {
			fail(w, 409, "更正未保存，请核对原始来源、关系与版本")
			return
		}
		respond(w, 200, entry)
	}))
}

// This action may clear a false automatic collision. Unlike importing a
// message, it needs an existing conflict and never appends a native row.
func (s *Server) restoreReviewedConflict(w http.ResponseWriter, r *http.Request) {
	m := s.manager
	m.op.Lock()
	defer m.op.Unlock()
	ctx := r.Context()
	view := m.roleMemory(ctx)
	id := r.PathValue("scope")
	sc, e := m.roleScope(ctx, id)
	if e != nil {
		fail(w, 404, "会话不存在")
		return
	}
	var item companion.SourceAudit
	if !decode(w, r, &item) {
		return
	}
	if item.Scope != view.publicID(id) {
		fail(w, 403, "请选择本会话的来源")
		return
	}
	item.Scope = id
	check := func() bool {
		if m.desktopRoundScope() != view.token || m.BotStatus().State != "disabled" || !m.Config().Companion.Permissions.Remember || ctx.Err() != nil {
			return false
		}
		if m.bridge == nil {
			return true
		}
		client, ok := m.native.(executionIdentity)
		if !ok {
			return false
		}
		binding, e := m.readWechatBinding()
		if e != nil || binding.Digest == "" {
			return false
		}
		live, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		login, e := client.ExecutionScope(live)
		return e == nil && login != "" && binding.Digest == fmt.Sprintf("%x", sha256.Sum256([]byte(login)))
	}
	if !view.store.CanReviewNativeSource(ctx, item) {
		fail(w, 409, "此来源已变化、缺少原生编号或已被人工隔离，未执行恢复")
		return
	}
	if !check() {
		fail(w, 409, "请先暂停 Agent，核对原登录身份和记忆权限")
		return
	}
	msg, e := m.native.Message(ctx, item.Trace)
	if e != nil || msg.ID != item.Trace || msg.AccountID != sc.Account || msg.ThreadID != sc.Thread || msg.SenderID == "" || msg.Direction != "incoming" || msg.ServerID == "" {
		fail(w, 409, "无法核实当前会话的原生收件记录")
		return
	}
	if m.bridge != nil && !bot.MatchesRepairReceipt(ctx, m.currentWorkerStateDir(), view.store, msg) {
		fail(w, 409, "缺少本次 AI 来源的匹配收件记录，未执行恢复")
		return
	}
	if !check() {
		fail(w, 409, "账号、来源或记忆权限已变化")
		return
	}
	in := companion.Input{Channel: "wechat", Account: sc.Account, Thread: sc.Thread, Sender: msg.SenderID, TraceID: msg.ID, MessageTime: msg.CreatedAt, Source: &companion.SourceRef{InstanceID: view.store.SourceInstanceID(), MessageID: msg.ID, ServerID: msg.ServerID}}
	ref, changed, e := view.store.ReconcileReviewedSource(ctx, in, item)
	if e != nil || !changed {
		fail(w, 409, "未能确认是旧数据编号复用，已保留隔离状态")
		return
	}
	m.record(bot.Record{Event: "source_identity_reconciled", Category: "system", ThreadID: sc.Thread, MessageID: msg.ID, Reason: "native_identity_verified_legacy_collision", Status: "completed", Origin: "admin"})
	respond(w, 200, map[string]any{"revision": ref.Revision, "changed": true, "originals_preserved": true, "wechat_sends": 0})
}
