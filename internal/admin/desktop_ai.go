package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
)

// DesktopAI is account-local. Only the desktop entrypoint may enable this
// provider. Never trust a client-supplied grant or model fingerprint.
type DesktopAI struct {
	Source   string `json:"source"`
	Inherit  bool   `json:"inherit"`
	Revision string `json:"revision"`
	Model    string `json:"model,omitempty"`
	Grant    string `json:"grant,omitempty"`
	Station  string `json:"station,omitempty"`
	Persona  string `json:"persona,omitempty"`
}

type desktopProjectHost interface {
	handle(http.ResponseWriter, *http.Request)
	session() desktopProjectAccess
}

// Private desktop results must be obtained anew from the active grant.
const privateExternalTool = "desktop_external"
const privateComfyTool = "desktop_comfy"
const privateRVCTool = "desktop_project_rvc"
const privateVoiceTool = "desktop_project_voice"
const privateTTSTool = "desktop_project_synthesize"
const privateMediaTool = "desktop_project_media"
const privateASRTool = "desktop_project_transcribe"
const privateWebTool = "desktop_public_web"
const privateShareTool = "desktop_public_share"

func desktopReader(name string) bool { return name == privateWebTool || name == privateShareTool }
func desktopEphemeral(name string) bool {
	return name == privateExternalTool || name == privateComfyTool || desktopReader(name) || name == privateRVCTool || name == privateVoiceTool || name == privateTTSTool || name == privateMediaTool || name == privateASRTool || name == privateDocumentOutputTool || name == privateAudioTool || name == privateDocumentTool
}

const privateDocumentOutputTool = "desktop_project_document_output"
const privateAudioTool = "desktop_project_audio"
const privateDocumentTool = "desktop_project_document"

type desktopProjectAccess interface {
	companion.ToolAccess
	SetTrace(companion.Input)
	MemoryResultAuthorization() string
	ValidateGenerationSources(context.Context) error
}
type desktopBridge interface {
	projects(*Manager) desktopProjectHost
	protect(string, []byte, bool) ([]byte, error)
	snapshot(context.Context, string, bool) (DesktopAI, error)
	bind(string, string) error
	verify(context.Context, string, DesktopAI) error
	reply(context.Context, string, DesktopAI, string, []map[string]string) (string, error)
}

func (c Config) linked() bool { return c.AI != nil && c.AI.Source == "station" }
func initDesktopAI(c *Config, b desktopBridge) error {
	if b == nil && c.AI == nil {
		return nil
	}
	if b != nil && c.AI == nil {
		c.AI = &DesktopAI{Source: "independent"}
		return nil
	}
	if b != nil {
		a := *c.AI
		if c.linked() && a.Grant != "" && a.Revision != "" && a.Station != "" && c.APIKey == "" && a.Inherit == (a.Persona != "") {
			return nil
		}
		if a == (DesktopAI{Source: "independent", Revision: a.Revision}) {
			return nil
		}
	}
	return errors.New("微信模型来源配置无效，已停止启动")
}

type localProviderKey struct{ URL, Key string }

func (m *Manager) prepareDesktopAI(old Config, c *Config, clear bool) error {
	if m.bridge == nil && c.AI == nil {
		return nil
	}
	if m.bridge == nil || c.AI == nil || old.AI == nil || old.AI.Revision != c.AI.Revision {
		return errors.New("模型来源已变化，请刷新后重试")
	}
	a := DesktopAI{Source: c.AI.Source, Revision: old.AI.Revision}
	switch a.Source {
	case "independent":
		if old.linked() && !clear && c.APIKey == "" {
			path := filepath.Join(m.dir, "independent-provider.bin")
			data, err := os.ReadFile(path)
			if err == nil {
				var saved localProviderKey
				data, err = m.bridge.protect(path, data, false)
				if err != nil || json.Unmarshal(data, &saved) != nil {
					return errors.New("独立模型密钥文件不可读")
				}
				if c.BaseURL == saved.URL {
					c.APIKey = saved.Key
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	case "station":
		if clear || c.APIKey != old.APIKey {
			return errors.New("连接工作站时无需填写本地密钥")
		}
		c.APIKey = ""
		c.Provider, c.Model, c.BaseURL = old.Provider, old.Model, old.BaseURL
		// Stopping must work even when the station is offline.
		if old.linked() && old.Enabled && !c.Enabled && old.AI.Inherit == c.AI.Inherit {
			a = *old.AI
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			snapshot, err := m.bridge.snapshot(ctx, m.dir, c.AI.Inherit)
			if err != nil {
				return err
			}
			a = snapshot
			a.Revision = old.AI.Revision
		}
	default:
		return errors.New("请选择独立配置或连接工作站")
	}
	if a != *old.AI {
		// Changing consent, model or persona never restarts or resumes old work.
		a.Revision = rand.Text()
		c.Enabled = false
	}
	c.AI = &a
	return nil
}
func (m *Manager) commitDesktopAI(old, c Config) error {
	if m.bridge == nil || old.AI.Revision == c.AI.Revision {
		return nil
	}
	if err := bot.CarryReceiptChecks(m.workerStateDir(old), m.workerStateDir(c), m.native.Account()); err != nil {
		return errors.New("无法保留原账号待核对的投递回执，已停止切换")
	}
	if c.linked() && !old.linked() {
		data, err := json.Marshal(localProviderKey{old.BaseURL, old.APIKey})
		if err != nil {
			return err
		}
		path := filepath.Join(m.dir, "independent-provider.bin")
		data, err = m.bridge.protect(path, data, true)
		if err != nil {
			return err
		}
		if err = writePrivate(path, data); err != nil {
			return err
		}
	}
	// The old worker has stopped before invalidating its revision.
	return m.bridge.bind(m.dir, c.AI.Revision)
}
func (m *Manager) currentWorkerStateDir() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateDirFor(m.config, m.executionEpoch)
}
func (m *Manager) workerStateDir(c Config) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateDirFor(c, m.executionEpoch)
}
func (m *Manager) stateDirFor(c Config, epoch string) string {
	rev := ""
	if c.AI != nil {
		rev = c.AI.Revision
	}
	if epoch != "" {
		return filepath.Join(m.stateDir, fmt.Sprintf("owner-%x", sha256.Sum256([]byte(epoch+"\x00"+rev))))
	}
	if rev == "" {
		return m.stateDir
	}
	return filepath.Join(m.stateDir, fmt.Sprintf("ai-%x", sha256.Sum256([]byte(rev))))
}

// The history view spans source changes. A retry must stay within the
// originating worker checkpoint, including an ownership handoff.
func (m *Manager) desktopRoundScopeLocked() string {
	if m.bridge == nil || m.config.AI == nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(m.stateDirFor(m.config, m.executionEpoch))))
}
func (m *Manager) desktopRoundScope() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.desktopRoundScopeLocked()
}

var errStationChanged = errors.New("工作站连接、模型或人格已变化。请在工作站允许微信连接，再重新保存模型来源")

type stationTextModel struct {
	cancel context.CancelCauseFunc
	m      *Manager
	c      Config
}

func (p stationTextModel) Complete(ctx context.Context, prompt string) (string, error) {
	return p.Chat(ctx, p.c.SystemPrompt, []map[string]string{{"role": "user", "content": prompt}})
}
func (p stationTextModel) Chat(ctx context.Context, system string, messages []map[string]string) (string, error) {
	answer, err := p.m.bridge.reply(ctx, p.m.dir, *p.c.AI, system, messages)
	if ctx.Err() == nil && errors.Is(err, errStationChanged) {
		p.cancel(err)
	}
	return answer, err
}

// The linked worker and its scheduler use only this revision’s role store
// and delivery records. No independent provider keys or tasks cross over.
func (m *Manager) runStationText(parent context.Context, c Config) {
	ctx, stop := context.WithCancelCause(parent)
	defer func() {
		stop(context.Canceled)
		if errors.Is(context.Cause(ctx), errStationChanged) {
			m.setState("station_reconnect")
			m.log("station_authorization_expired")
		}
	}()
	check := func(ctx context.Context) error {
		if err := m.checkWechatSubmission(ctx); err != nil {
			return err
		}
		err := m.bridge.verify(ctx, m.dir, *c.AI)
		if ctx.Err() == nil && errors.Is(err, errStationChanged) {
			stop(err)
		}
		return err
	}
	if check(ctx) != nil {
		if ctx.Err() != nil {
			return
		}
		m.setState("error")
		m.log("station_authorization_expired")
		return
	}
	rules := map[string]bot.GroupRule{}
	for _, r := range c.GroupRules {
		rules[r.ID] = bot.GroupRule{Mode: r.Mode, Prefix: r.Prefix, Persona: r.Persona, ForceReplyWhenMentioned: r.ForceReplyWhenMentioned, MentionContextEachSide: r.MentionContextEachSide}
	}
	friendCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	m.warmFriends(friendCtx)
	cancel()
	c.friendIDs = m.cachedFriends()
	provider := stationTextModel{m: m, c: c, cancel: stop}
	var model bot.Model = provider
	var scheduleStore *companion.Store
	if c.Companion.Enabled {
		store, release, err := m.acquireStationMemory(m.workerStateDir(c))
		if err != nil {
			m.setState("error")
			m.log("station_memory_unavailable")
			return
		}
		defer release()
		scheduleStore = store
		settings := c.sharedCompanion()
		settings.Permissions.Proactive = false
		settings.Permissions.SendImage = false
		settings.Permissions.SendVoice = false
		settings.Permissions.SendVideo = false
		settings.Permissions.SendFile = false
		character, err := companion.New(settings, store, provider, c.SystemPrompt)
		if err != nil {
			m.setState("error")
			m.log("character_configuration_error")
			return
		}
		character.Tools = m.stationConversationTools(store, *c.AI)
		character.MaxToolCalls = agentTurnToolLimit
		model = character
	}
	worker, err := bot.New(bot.Config{
		SyncProgress:       m.reportSyncProgress,
		OnDemandAttachment: m.stationAttachmentIntake,
		ScopeHistory:       true, MentionHistoryAllowed: m.mentionHistoryAllowed, ResumeDirectModel: true, BeforeSubmit: check, AuthorizeThread: m.authorizeConversation, Draining: m.draining,
		StateDir: m.workerStateDir(c), Options: &c.Behavior, AllowedThreads: c.allowed(), Prefix: c.Prefix, MaxAge: time.Duration(c.MaxAgeSeconds) * time.Second,
		GroupRules: rules, Log: m.log, Record: m.record,
	}, m.native, model, m.native)
	if err != nil {
		m.setState("error")
		m.log("bot_configuration_error")
		return
	}
	m.setWorker(worker)
	defer m.clearWorker(worker)
	m.setState("running")
	if queue := m.stationSchedule(); queue != nil && queue.ai == *c.AI && scheduleStore != nil {
		scheduleCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); queue.run(scheduleCtx, scheduleStore) }()
		defer func() { cancel(); <-done }()
	}
	if err = worker.Run(ctx); err != nil && ctx.Err() == nil {
		m.setState("error")
		if botFailureReason(err) == "bot_event_read_failed" {
			m.tripProtection("event_read_failed", 0)
		}
		m.log("bot_stopped_check_connection_or_checkpoint")
	}
	if ctx.Err() == nil && m.draining() {
		m.setState("drained")
	}
}
