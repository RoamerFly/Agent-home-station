package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"wechat-bot/internal/companion"
)

type recoveredMusicRecipe struct {
	Title      string `json:"title"`
	SourceHash string `json:"reference_source_sha256"`
	songSpec
}

// Recovery reads the actual incoming message, preserving its recipient and scope.
// A deterministic task and the existing effect ledger prevent double generation.
func (s *Server) recoverMusicMessage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MessageID         string `json:"message_id"`
		PreparedJob       string `json:"prepared_job_id"`
		RedeliverPrepared bool   `json:"redeliver_prepared"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.RedeliverPrepared && in.PreparedJob == "" {
		fail(w, 400, "重新交付必须指定已准备完成的新歌曲任务")
		return
	}
	m := s.manager
	m.op.Lock()
	defer m.op.Unlock()
	msg, err := m.native.Message(r.Context(), in.MessageID)
	if err != nil || msg.ID != in.MessageID || msg.AccountID != m.native.Account() || msg.SenderID == "" || msg.Direction != "incoming" || !permittedRecipient(m.Config().Config, msg.ThreadID) {
		fail(w, 400, "未找到已授权会话中的接收消息")
		return
	}
	at, err := time.Parse(time.RFC3339Nano, msg.CreatedAt)
	if err != nil || time.Since(at) > 24*time.Hour || at.After(time.Now().Add(time.Minute)) || !strings.Contains(msg.Body, "歌") && !strings.Contains(msg.Body, "唱") {
		fail(w, 400, "仅支持24小时内的歌曲请求")
		return
	}
	ac := m.agent.config()
	if !ac.Enabled || !ac.TasksEnabled || !m.localMusicPluginConfigured(r.Context()) {
		fail(w, 409, "请先开启Agent持续任务和本地歌曲生成")
		return
	}
	id := agentID(m.native.Account(), msg.ThreadID, msg.ID, "manual-music-recovery")
	// Explicit administrator redelivery adopts ONE newly prepared take. The
	// old delivery remains immutable; the new job is the idempotency identity.
	if in.RedeliverPrepared {
		id = agentID(id, in.PreparedJob)
	}
	for _, t := range m.agent.list(m.native.Account(), msg.ThreadID) {
		if t.ID == id {
			// A previous recovery may have delivered only a truthful text
			// fallback after the bridge was unavailable. It has no MusicJob and
			// is therefore safe to continue with a new durable recovery round.
			// Preserve the old task and derive a stable retry ID so repeated
			// administrator clicks remain idempotent once a real job exists.
			if t.MusicJob == "" && (t.State == "completed" || t.State == "needs_review" || t.State == "cancelled") {
				id = agentID(id, "retry-after-no-music-job")
				continue
			}
			respond(w, 200, t)
			return
		}
		if !in.RedeliverPrepared && t.OriginTrace == msg.ID && t.MusicJob != "" {
			respond(w, 200, t)
			return
		}
	}
	m.agent.mu.Lock()
	exists := false
	for _, op := range m.agent.data.Operations {
		if op.Thread != msg.ThreadID || op.Tool != "music_local_start" {
			continue
		}
		var result map[string]any
		_ = json.Unmarshal([]byte(op.Result), &result)
		if op.ID == agentID(m.native.Account(), msg.ThreadID, msg.ID, op.Tool, string(op.Arguments)) {
			// A failed bridge connection creates a durable operation record but
			// never returns a job ID.  That record must not permanently block an
			// administrator recovery after the bridge is repaired.  Keep the
			// idempotency guard for completed/running calls and for any failure
			// that already carries a real provider job identity.
			jobID, hasJobID := result["job_id"].(string)
			if jobID == "" {
				jobID, hasJobID = result["id"].(string)
			}
			exists = op.State != "needs_review" || hasJobID && jobID != ""
			break
		}
	}
	m.agent.mu.Unlock()
	if exists && !in.RedeliverPrepared {
		fail(w, 409, "原消息已有生成操作记录，请检查原任务，未重复生成")
		return
	}
	t := agentTask{ID: id, Account: m.native.Account(), Thread: msg.ThreadID, Sender: msg.SenderID, Title: "补办歌曲请求", RequestedText: msg.Body, Checkpoint: msg.Body, State: "pending", Next: time.Now(), OriginTrace: msg.ID, QuoteServerID: msg.ServerID, RecoveryMessageID: msg.ID}
	// A recovery round has a new trace. Bind it to the exact native event so
	// group tools and the delivery worker can verify the original requester.
	origin := companion.Input{Channel: "wechat", Account: t.Account, Thread: t.Thread, Sender: t.Sender, TraceID: msg.ID, MessageTime: msg.CreatedAt, Source: &companion.SourceRef{InstanceID: m.memory.SourceInstanceID(), MessageID: msg.ID, ServerID: msg.ServerID}}
	access := &permittedTools{manager: m, trace: origin}
	t.OwnerRequested = access.privileged()
	if source, ok := m.memory.SourceForInput(origin); ok {
		access.trace.Source = source
		t.Constraints = access.taskConstraints("music_recovery", "", "", "")
	} else if strings.HasSuffix(t.Thread, "@chatroom") && m.Config().Companion.Permissions.Remember {
		fail(w, 409, "无法核对该群歌曲请求的当前来源，请检查原消息是否已更正或遗忘")
		return
	}
	if in.PreparedJob != "" {
		if !validID(in.PreparedJob) || !m.Config().Companion.Permissions.SendVoice {
			fail(w, 400, "准备任务编号无效或未允许语音")
			return
		}
		for _, old := range m.agent.list(m.native.Account(), "") {
			if old.MusicJob == in.PreparedJob {
				fail(w, 409, "该歌曲已关联其他交付任务，请检查原任务，未重复安排")
				return
			}
		}
		p := &permittedTools{manager: m, trace: companion.Input{Channel: "wechat", Account: t.Account, Thread: t.Thread, Sender: t.Sender, TraceID: t.OriginTrace}}
		ctx := withLocalMusicRecovery(r.Context(), t, in.PreparedJob)
		b, _, err := p.yueRequest(ctx, "GET", "/jobs/"+in.PreparedJob, nil, "")
		var job struct {
			ID            string               `json:"id"`
			State         string               `json:"state"`
			ReferenceUsed bool                 `json:"reference_used"`
			Recipe        recoveredMusicRecipe `json:"recipe"`
		}
		if err != nil || json.Unmarshal(b, &job) != nil || job.ID != in.PreparedJob {
			fail(w, 409, "需要已完成且保存真实配方的YuE或RVC歌曲；不会把未知文件当翻唱")
			return
		}
		var recovered struct {
			ID     string               `json:"id"`
			Title  string               `json:"title"`
			Recipe recoveredMusicRecipe `json:"recipe"`
		}
		err = p.prepareMusic(ctx, "/jobs/"+in.PreparedJob, map[string]any{"action": "recover_recipe", "id": in.PreparedJob, "status": job}, &recovered, func() error {
			// The package can normalize the provider's source hash, but cannot
			// invent a recipe, choose another voice/source, or adopt another job.
			if recovered.ID != in.PreparedJob || recovered.Title != job.Recipe.Title || songTitle(recovered.Title) == "" {
				return errors.New("music_recovery_identity_changed")
			}
			expected := job.Recipe
			if recovered.Recipe.ReferenceHash != expected.ReferenceHash {
				if len(expected.SourceHash) != 64 || strings.Trim(expected.SourceHash, "0123456789abcdef") != "" || recovered.Recipe.ReferenceHash != expected.SourceHash {
					return errors.New("music_recovery_source_changed")
				}
				expected.ReferenceHash = recovered.Recipe.ReferenceHash
			}
			a, _ := json.Marshal(expected)
			b, _ := json.Marshal(recovered.Recipe)
			if !sameJSON(a, b) {
				return errors.New("music_recovery_recipe_changed")
			}
			return nil
		})
		if err != nil {
			fail(w, 409, "需要已完成且保存真实配方的YuE或RVC歌曲；不会把未知文件当翻唱")
			return
		}
		t.MusicJob = in.PreparedJob
		t.MusicTitle = songTitle(recovered.Title)
		t.MusicKind = "voice"
		t.MusicSpec = &recovered.Recipe.songSpec
		// A prepared provider job can name a managed voice or recording.
		// Bind it under the original requester before accepting the handoff.
		t.MusicResources, err = p.musicResourceDigest(ctx, t.MusicSpec, t.Sender, true)
		if err != nil || !m.Config().Companion.Permissions.SendVoice || m.validateTaskSource(t) != nil {
			fail(w, 409, "原歌曲来源、声线或语音权限已变化，未安排补发")
			return
		}
		t.MusicDeadline = time.Now().Add(30 * time.Minute)
		t.State = "waiting"
		t.Checkpoint = "管理员已准备完成歌曲，补发原请求；只查询并交付，不重新生成或转换"
		t.Title = "补发歌曲 · " + t.MusicTitle
	}
	if err := m.agent.task(t); err != nil {
		// A previous no-job fallback may already be archived. Preserve that
		// history and create a fresh administrator retry identity instead of
		// treating the archived task ID as a permanent lock.
		if strings.Contains(err.Error(), "任务已结束并移出活跃队列") {
			t.ID = agentID(t.ID, "retry", randomToken())
			if retryErr := m.agent.task(t); retryErr == nil {
				respond(w, http.StatusCreated, t)
				return
			} else {
				err = retryErr
			}
		}
		fail(w, 500, err.Error())
		return
	}
	respond(w, 201, t)
}
