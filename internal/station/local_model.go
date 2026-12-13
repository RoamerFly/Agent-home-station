package station

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"wechat-bot/internal/billing"
	"wechat-bot/internal/characterrefs"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/hostfile"
)

// LocalModelSettings is the non-secret configuration for the independent
// local conversation.  API credentials are intentionally not part of this
// value: it is safe to return from the local management API.
type LocalModelSettings struct {
	Revision         uint64 `json:"revision"`
	Provider         string `json:"provider"`
	BaseURL          string `json:"base_url"`
	Model            string `json:"model"`
	MaxTokens        int    `json:"max_tokens"`
	ThinkingEnabled  bool   `json:"thinking_enabled"`
	ReasoningEffort  string `json:"reasoning_effort"`
	TaskReasoning    string `json:"task_reasoning,omitempty"`
	DirectMediaInput bool   `json:"direct_media_input"`
	Persona          string `json:"persona"`
	KeyConfigured    bool   `json:"key_configured"`
}

// LocalModelInput uses Revision as a compare-and-swap precondition.  An empty
// APIKey keeps the already saved key; ClearKey explicitly removes it.
type LocalModelInput struct {
	LocalModelSettings
	APIKey   string `json:"api_key,omitempty"`
	ClearKey bool   `json:"clear_key"`
}

// localChatModelSelection changes one local chat turn without saving a new
// global model configuration. Empty values inherit the saved settings; the
// pointer distinguishes an explicit thinking-off choice from inheritance.
type localChatModelSelection struct {
	Model           string `json:"model,omitempty"`
	ThinkingEnabled *bool  `json:"thinking_enabled,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

func (selection localChatModelSelection) apply(settings *LocalModelSettings) error {
	if settings.Provider != "deepseek" && (selection.ThinkingEnabled != nil || selection.ReasoningEffort != "") {
		return errors.New("当前模型接口不支持按轮选择思考程度")
	}
	if selection.Model != "" {
		if len(selection.Model) > 128 || !utf8.ValidString(selection.Model) || strings.IndexFunc(selection.Model, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
			return errors.New("本轮模型名称无效")
		}
		settings.Model = selection.Model
	}
	if selection.ThinkingEnabled != nil {
		settings.ThinkingEnabled = *selection.ThinkingEnabled
	}
	if selection.ReasoningEffort != "" {
		if selection.ReasoningEffort != "low" && selection.ReasoningEffort != "high" && selection.ReasoningEffort != "max" {
			return errors.New("本轮思考程度无效")
		}
		settings.ReasoningEffort = selection.ReasoningEffort
		if selection.ThinkingEnabled == nil {
			settings.ThinkingEnabled = true
		}
	}
	// Explicit UI choice takes precedence over the Agent's automatic
	// task_reasoning tool for this turn. Merely changing the model retains the
	// saved task reasoning policy.
	if selection.ThinkingEnabled != nil || selection.ReasoningEffort != "" {
		settings.TaskReasoning = "off"
		if settings.ThinkingEnabled {
			settings.TaskReasoning = settings.ReasoningEffort
		}
	}
	return nil
}

type localModelRecord struct {
	LocalModelSettings
	APIKey string `json:"api_key,omitempty"`
}

type localModelStore struct {
	dataDir     string
	path        string
	personaPath string
	mu          sync.Mutex
}

var errLocalModelRevision = errors.New("本机聊天模型设置已更新，请刷新后再保存")

func newLocalModelStore(dir string) *localModelStore {
	return &localModelStore{dataDir: dir, path: filepath.Join(stationAuthorityDir(dir), "local-model.json")}
}

func defaultLocalModelSettings() LocalModelSettings {
	return LocalModelSettings{
		Provider:        "deepseek",
		BaseURL:         "https://api.deepseek.com",
		Model:           "deepseek-flash",
		MaxTokens:       4096,
		ThinkingEnabled: true,
		// "medium" is not a provider value: it silently degraded to "low", so the
		// default is now the strongest supported setting.
		ReasoningEffort: "max",
		Persona:         companion.FriendlyPersona,
	}
}

func (s *localModelStore) View() (LocalModelSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.readLocked()
	if err != nil {
		return LocalModelSettings{}, err
	}
	return localModelView(record), nil
}

// Save atomically replaces the private record only after validating the new
// settings and its Revision.  Validation constructs no network request.
func (s *localModelStore) Save(input LocalModelInput) (LocalModelSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Atomic replacement alone does not protect a CAS across two instances.
	release, err := hostfile.Lock(s.path + ".lock")
	if err != nil {
		return LocalModelSettings{}, errors.New("本机聊天模型设置暂不可写")
	}
	defer release()
	if input.ClearKey && strings.TrimSpace(input.APIKey) != "" {
		return LocalModelSettings{}, errors.New("清除密钥时不能同时填写 API Key")
	}
	current, err := s.readLocked()
	if err != nil {
		return LocalModelSettings{}, err
	}
	if input.Revision != current.Revision {
		return LocalModelSettings{}, errLocalModelRevision
	}
	if current.Revision == ^uint64(0) {
		return LocalModelSettings{}, errors.New("本机聊天模型设置版本已达上限，原配置未修改")
	}
	key := current.APIKey
	if input.ClearKey {
		key = ""
	} else if input.APIKey != "" {
		key = input.APIKey
	} else if key != "" && (input.Provider != current.Provider || input.BaseURL != current.BaseURL) {
		return LocalModelSettings{}, errors.New("更换服务商或接口地址时请重新填写对应的 API Key，或先清除旧密钥")
	}
	next := localModelRecord{LocalModelSettings: input.LocalModelSettings, APIKey: key}
	if s.personaPath != "" {
		// The shared Markdown is authoritative. A stale model form may still
		// submit the old field, but it cannot replace the main character.
		if input.Persona != "" && input.Persona != current.Persona {
			return LocalModelSettings{}, errors.New("主角色请在角色文档中编辑")
		}
		next.Persona = current.Persona
	}
	next.Revision = current.Revision + 1
	next.KeyConfigured = key != ""
	if err := validateLocalModelRecord(next); err != nil {
		return LocalModelSettings{}, err
	}
	data, err := json.Marshal(next)
	if err != nil {
		return LocalModelSettings{}, errors.New("无法编码本机聊天模型设置")
	}
	if err := hostfile.WritePrivate(s.path, data); err != nil {
		return LocalModelSettings{}, err
	}
	return localModelView(next), nil
}

// Client creates the configured language model without writing an additional
// credential file.  The optional callback is forwarded to the host's billing
// store and receives only provider-reported usage.
func (s *localModelStore) Client(onUsage ...func(deepseek.Usage)) (companion.LanguageModel, error) {
	model, _, err := s.ClientSnapshot(onUsage...)
	return model, err
}

// ClientSnapshot returns the exact non-secret settings used to construct the
// client.  Callers can safely use the snapshot for request auditing and
// billing even if a concurrent save happens immediately afterwards.
func (s *localModelStore) ClientSnapshot(onUsage ...func(deepseek.Usage)) (companion.LanguageModel, LocalModelSettings, error) {
	return s.ClientSnapshotForSelection(localChatModelSelection{}, onUsage...)
}

// ClientSnapshotForSelection uses the saved provider, endpoint and private key
// while applying a model/thinking choice to this client only. The returned
// settings describe the effective request for usage accounting.
func (s *localModelStore) ClientSnapshotForSelection(selection localChatModelSelection, onUsage ...func(deepseek.Usage)) (companion.LanguageModel, LocalModelSettings, error) {
	return s.clientSnapshotForRole(selection, true, onUsage...)
}

func (s *localModelStore) clientSnapshotForRole(selection localChatModelSelection, includeWorkstation bool, onUsage ...func(deepseek.Usage)) (companion.LanguageModel, LocalModelSettings, error) {
	s.mu.Lock()
	record, err := s.readLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, LocalModelSettings{}, err
	}
	settings := localModelView(record)
	if err := selection.apply(&settings); err != nil {
		return nil, settings, err
	}
	if record.APIKey != "" && strings.Contains(settings.Model, record.APIKey) {
		return nil, LocalModelSettings{}, errors.New("本轮模型名称无效")
	}
	record.LocalModelSettings = settings
	if !includeWorkstation {
		settings.Persona, record.Persona = "", ""
	} else if s.personaPath != "" {
		content, _, readErr := readSharedPersonaDocument(s.personaPath)
		if readErr != nil {
			return nil, settings, errors.New("角色文档不可读")
		}
		settings.Persona = characterrefs.Append(s.personaPath, content, sharedPersonaDocumentLimit)
		record.Persona = settings.Persona
	}
	if record.APIKey == "" {
		return nil, settings, errors.New("本机聊天尚未配置模型密钥")
	}
	var usage func(deepseek.Usage)
	if len(onUsage) > 0 {
		usage = onUsage[0]
	}
	thinking := record.ThinkingEnabled
	model, err := deepseek.NewWithAPIKey(deepseek.Config{
		BaseURL:           record.BaseURL,
		Model:             record.Model,
		SystemPrompt:      record.Persona,
		MaxTokens:         record.MaxTokens,
		ThinkingEnabled:   &thinking,
		ReasoningEffort:   record.ReasoningEffort,
		Compatible:        record.Provider == "openai-compatible",
		AllowLoopbackHTTP: true,
		OnUsage:           usage,
	}, record.APIKey)
	if err != nil {
		return nil, settings, err
	}
	return model, settings, nil
}

var errModelScopeChanged = errors.New("模型或角色设置已变化，本次生成结果已停用")

// A retry and its result belong to the same model revision and effective
// persona. A task with inheritance off never opens the main role document.
func (s *localModelStore) modelGuard(settings LocalModelSettings, usesDocument bool) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := s.View()
		if err != nil || current.Revision != settings.Revision {
			return errModelScopeChanged
		}
		if usesDocument && s.personaPath != "" {
			content, _, err := readSharedPersonaDocument(s.personaPath)
			if err != nil || characterrefs.Append(s.personaPath, content, sharedPersonaDocumentLimit) != settings.Persona {
				return errModelScopeChanged
			}
		}
		return nil
	}
}

func (s *localModelStore) applicationGuard(app string, profile localAppPersona, settings LocalModelSettings, usesDocument bool) func(context.Context) error {
	modelCurrent := s.modelGuard(settings, usesDocument && profile.IncludeWorkstation)
	return func(ctx context.Context) error {
		current, err := (localAppPersonaStore{dir: s.dataDir}).View(app)
		if err != nil || current != profile {
			return errModelScopeChanged
		}
		return modelCurrent(ctx)
	}
}

// Recognition and interest analysis use business evidence only. App role
// edits do not invalidate these tasks, but model or account changes do.
func (s *localModelStore) neutralCreatorChat(ctx context.Context, model companion.LanguageModel, settings LocalModelSettings, policy, content string, authorize func() error) (string, error) {
	modelCurrent := s.modelGuard(settings, false)
	current := func(ctx context.Context) error {
		if err := modelCurrent(ctx); err != nil {
			return err
		}
		return authorize()
	}
	if err := current(ctx); err != nil {
		return "", err
	}
	answer, err := model.Chat(deepseek.WithRequestGuard(ctx, current), policy, []map[string]string{{"role": "user", "content": content}})
	if changed := current(ctx); changed != nil {
		return "", changed
	}
	return answer, err
}

func (s *localModelStore) creatorBillingConfig(settings LocalModelSettings) billing.ModelConfig {
	config := billing.ModelConfig{Provider: settings.Provider, BaseURL: settings.BaseURL, Model: settings.Model}
	s.mu.Lock()
	record, err := s.readLocked()
	s.mu.Unlock()
	if err == nil && record.Revision == settings.Revision && record.BaseURL == settings.BaseURL {
		config.APIKey = record.APIKey
	}
	return config
}

// Models fetches the provider's catalogue only when explicitly requested by
// the UI. The configured model remains available as a fallback when the
// catalogue or credentials are unavailable; callers can display err as a
// nonfatal status alongside that fallback.
func (s *localModelStore) Models(ctx context.Context) ([]string, error) {
	return s.catalogue(ctx, nil)
}

func (s *localModelStore) catalogue(ctx context.Context, current func(LocalModelSettings) bool) ([]string, error) {
	model, settings, err := s.clientSnapshotForRole(localChatModelSelection{}, false)
	fallback := []string{}
	if settings.Model != "" {
		fallback = append(fallback, settings.Model)
	}
	if err != nil {
		return fallback, err
	}
	client, ok := model.(*deepseek.Client)
	if !ok {
		return fallback, errors.New("当前模型不支持查询目录")
	}
	defer client.CloseIdleConnections()
	if current != nil && !current(settings) {
		return nil, errModelScopeChanged
	}
	models, err := client.Models(ctx)
	if err := s.modelGuard(settings, false)(ctx); err != nil {
		return nil, err
	}
	if err != nil {
		return fallback, err
	}
	for _, name := range models {
		if name == settings.Model {
			return models, nil
		}
	}
	return append(fallback, models...), nil
}

func (s *localModelStore) readLocked() (localModelRecord, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return localModelRecord{LocalModelSettings: defaultLocalModelSettings()}, nil
	}
	if err != nil || len(data) > 128<<10 {
		return localModelRecord{}, errors.New("无法读取本机聊天模型设置")
	}
	var record localModelRecord
	if json.Unmarshal(data, &record) != nil || record.Revision == 0 || validateLocalModelRecord(record) != nil {
		return localModelRecord{}, errors.New("本机聊天模型设置损坏，原文件未被覆盖")
	}
	return record, nil
}

func localModelView(record localModelRecord) LocalModelSettings {
	view := record.LocalModelSettings
	view.KeyConfigured = record.APIKey != ""
	return view
}

func validateLocalModelRecord(record localModelRecord) error {
	if record.APIKey != "" && (strings.Contains(record.Model, record.APIKey) || strings.Contains(record.BaseURL, record.APIKey) || strings.Contains(record.Persona, record.APIKey)) {
		return errors.New("请仅在密钥字段中填写 API Key")
	}
	if err := companion.ValidateTaskReasoningMode(record.TaskReasoning); err != nil {
		return err
	}
	if record.Provider != "deepseek" && record.Provider != "openai-compatible" {
		return errors.New("请选择支持的本机聊天 API 服务商类型")
	}
	if strings.TrimSpace(record.Persona) == "" || len(record.Persona) > 16384 || !utf8.ValidString(record.Persona) {
		return errors.New("本机聊天角色提示词不能为空，且不能超过 16 KiB")
	}
	// Reuse the provider constructor's exact endpoint, model, token, reasoning
	// and credential checks. Construction is local and never makes a request.
	thinking := record.ThinkingEnabled
	key := localValidationAPIKey(record.APIKey)
	_, err := deepseek.NewWithAPIKey(deepseek.Config{
		BaseURL:           record.BaseURL,
		Model:             record.Model,
		SystemPrompt:      record.Persona,
		MaxTokens:         record.MaxTokens,
		ThinkingEnabled:   &thinking,
		ReasoningEffort:   record.ReasoningEffort,
		Compatible:        record.Provider == "openai-compatible",
		AllowLoopbackHTTP: true,
	}, key)
	if err != nil {
		return errors.New("请检查本机聊天模型地址、名称、输出和思考设置")
	}
	if record.KeyConfigured != (record.APIKey != "") {
		return errors.New("本机聊天模型设置中的密钥状态不一致")
	}
	return nil
}

func localValidationAPIKey(key string) string {
	if key != "" {
		return key
	}
	return "local-validation-key-000000000000"
}
