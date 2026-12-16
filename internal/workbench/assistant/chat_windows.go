package assistant

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/externalbridge"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/publicbridge"
	"wechat-bot/internal/workbenchlink"
)

type chatLibrary interface {
	ChatAccount(mid, login string) bool
	ChatTools() []mcptools.Tool
	ChatRead(context.Context, string, string, string, json.RawMessage) (string, error)
}
type chatRequest struct {
	Action    string `json:"action"`
	Account   string `json:"account"`
	Login     string `json:"login"`
	Revision  string `json:"revision"`
	ReadCache bool   `json:"read_cache"`
	Project   string `json:"project,omitempty"`
	grant     projectGrant
	Public    string `json:"public,omitempty"`
	network   *publicGrant
	Comfy     string `json:"comfy,omitempty"`
	local     *comfyGrant
	Scope     string `json:"scope"`
	ID        string `json:"request_id"`
	Text      string `json:"text"`
	Cursor    int    `json:"cursor"`
}
type chatLine struct {
	ID    string    `json:"id"`
	Role  string    `json:"role"`
	Text  string    `json:"text"`
	Time  time.Time `json:"time"`
	Reads []string  `json:"reads,omitempty"`
}
type chatPage struct {
	owner  string
	Scope  string     `json:"scope"`
	Items  []chatLine `json:"items"`
	Cursor int        `json:"next_cursor"`
	Notice string     `json:"notice,omitempty"`
}

// Bilibili exposes a public UID. Douyin resolves the private owner internally.
func resolveChatOwner(lib chatLibrary, account, login string) (string, error) {
	if resolver, ok := lib.(interface{ ChatOwner(string) (string, error) }); ok {
		if account != "" {
			return "", errChatChanged
		}
		owner, e := resolver.ChatOwner(login)
		if e != nil {
			return "", errChatChanged
		}
		return owner, nil
	}
	if account != "" && !commentID.MatchString(account) {
		return "", errChatChanged
	}
	return account, nil
}

func (s *Store) registerChat(lifetime context.Context, mux *http.ServeMux, lib chatLibrary) {
	s.registerArchive(mux, lib)
	s.registerProjects(mux, lib)
	s.registerPublic(mux, lib)
	s.registerComfy(mux, lib)
	mux.HandleFunc("POST /api/chat", func(w http.ResponseWriter, r *http.Request) {
		var q chatRequest
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		if !readRequest(r, &q) || q.Cursor < 0 {
			http.Error(w, "对话参数无效", 400)
			return
		}
		owner, e := resolveChatOwner(lib, q.Account, q.Login)
		if e != nil || owner == "" && (q.ReadCache || q.Project != "") {
			respond(w, nil, errChatChanged)
			return
		}
		q.Account = owner
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		stop := context.AfterFunc(lifetime, cancel)
		defer stop()
		out, err := s.chat(ctx, lib, q)
		respond(w, out, err)
	})
}

var errChatChanged = errors.New("账号、角色或模型已变化，请刷新总览后重试")
var errChatModel = errors.New("对话未完成，请检查模型服务和工具支持，或缩小本次查询范围")

type chatPin struct{ Station, Persona string }

func (s *Store) chatIdentity(ctx context.Context, cfg settings) (chatPin, error) {
	if cfg.Source == "station" {
		reply, e := s.station(ctx, cfg, workbenchlink.Request{Operation: "review-context", Revision: cfg.Revision, Inherit: cfg.Inherit})
		if e != nil || reply.Meter.StationRevision == "" {
			if s.app == "douyin" {
				return chatPin{}, errors.New("请先核对工作站连接和授权。若评论草稿可用但无法聊天，请更新到支持抖音聊天的工作站，重新授权并保存连接")
			}
			return chatPin{}, errors.New("请先核对工作站连接和授权")
		}
		if !reply.ChatAvailable {
			return chatPin{}, errors.New("当前工作站只支持评论生成。对话需要配套新版工作站")
		}
		return chatPin{reply.Meter.StationRevision, reply.Meter.PersonaVersion}, nil
	}
	if !cfg.public().Ready {
		return chatPin{}, errors.New("请先核对独立 AI 设置")
	}
	return chatPin{}, nil
}

func (s *Store) chat(ctx context.Context, lib chatLibrary, q chatRequest) (chatPage, error) {
	var out chatPage
	cfg, err := s.read()
	if err != nil {
		return out, err
	}
	if cfg.Revision == "" || cfg.Revision != q.Revision || !lib.ChatAccount(q.Account, q.Login) {
		return out, errChatChanged
	}
	if q.Action != "history" && q.Action != "send" {
		return out, errConflict
	}
	pin, err := s.chatIdentity(ctx, cfg)
	if err != nil {
		return out, err
	}
	base := chatScope(s.app, q.Account, q.Login, cfg.Source, cfg.Revision, pin, q.ReadCache)
	grant, scope, err := s.projectSession(ctx, base, q.Project)
	if err != nil {
		return out, err
	}
	q.grant = grant
	q.network, scope, err = s.publicSession(scope, q.Public)
	if err != nil {
		return out, err
	}
	out.owner = chatScope(s.app, q.Account, q.Login, cfg.Source, cfg.Revision, pin, false)
	if q.Comfy != "" {
		g := s.comfy.Load()
		if q.network != nil || g == nil || g.id != q.Comfy || g.base != scope || g.owner != out.owner {
			return out, comfybridge.ErrAccess
		}
		q.local, scope = g, g.scope
	}
	if (q.Action == "send" || q.Cursor != 0) && scope != q.Scope {
		return out, errChatChanged
	}
	check := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, e := s.read()
		if e != nil || current != cfg || !lib.ChatAccount(q.Account, q.Login) {
			return errChatChanged
		}
		if q.local != nil && s.comfy.Load() != q.local {
			return comfybridge.ErrAccess
		}
		if q.network != nil && s.public.Load() != q.network {
			return publicbridge.ErrAccess
		}
		if grant.ID != "" {
			return s.projectCurrent(ctx, grant)
		}
		return nil
	}
	out.Scope = scope
	name := "chat-" + scope
	var lines []chatLine
	if q.Action == "send" {
		q.Text = strings.TrimSpace(q.Text)
		if q.ID == "" || len(q.ID) > 128 || q.Text == "" || utf8.RuneCountInString(q.Text) > 16000 || q.Cursor != 0 {
			return out, errors.New("请输入有效的聊天消息")
		}
		unlock, e := hostfile.TryLock(filepath.Join(s.dir, name+".lock"))
		if e != nil {
			return out, errors.New("本会话正在处理消息，请稍后刷新")
		}
		defer unlock()
	}
	if err = s.record(name+".bin", &lines, nil); err != nil {
		return out, err
	}
	if q.Action == "send" {
		seen := false
		for _, line := range lines {
			if line.Role == "user" && line.ID == q.ID {
				if line.Text != q.Text {
					return out, errConflict
				}
				seen = true
				break
			}
		}
		if !seen {
			start := time.Now().UTC()
			task := generation{ChatSession: scope, ChatPublic: q.network != nil && q.network.external == nil, ChatExternal: q.network != nil && q.network.external != nil, ChatComfy: q.local != nil, ChatCache: q.ReadCache, ChatProject: grant.ID != "", ID: rand.Text(), Application: s.app, Target: Target{Scope: "chat", Account: q.Account}, Source: cfg.Source, Model: cfg.Model, Revision: cfg.Revision, Started: start}
			if cfg.Source == "station" {
				task.Model = ""
			}
			if _, err = s.generations(&task); err != nil {
				return out, err
			}
			answer, reads, e := s.converse(ctx, lib, cfg, q, pin, lines, &task, check)
			if e == nil && cfg.Source == "station" {
				var now chatPin
				if now, e = s.chatIdentity(ctx, cfg); e == nil && now != pin {
					e = errChatChanged
				}
			}
			if e == nil {
				e = check(ctx)
			}
			if s.finishGeneration(ctx, &task, e) != nil && e == nil {
				out.Notice = "本轮用量未能完整保存"
			}
			if e != nil {
				return out, e
			}
			var disk []chatLine
			err = s.record(name+".bin", &disk, func() error {
				if ctx.Err() != nil || len(disk) != len(lines) {
					return errConflict
				}
				disk = append(disk, chatLine{ID: q.ID, Role: "user", Text: q.Text, Time: start}, chatLine{ID: q.ID, Role: "assistant", Text: answer, Time: time.Now().UTC(), Reads: reads})
				return nil
			})
			if err != nil {
				return out, err
			}
			lines = disk
		}
	}
	if err = check(ctx); err != nil {
		return out, err
	}
	end := len(lines)
	if q.Cursor > 0 {
		end = min(end, q.Cursor)
	}
	out.Cursor = max(0, end-50)
	out.Items = lines[out.Cursor:end]
	return out, nil
}

// Persist completed user/assistant pairs only. Raw tool data, model reasoning,
// system messages and account credentials are excluded from history.
func chatTurns(lines []chatLine, text string) []map[string]string {
	first := len(lines)
	bytes := len(text)
	for first >= 2 && len(lines)-first < 40 {
		bytes += len(lines[first-1].Text) + len(lines[first-2].Text)
		if bytes > 96<<10 {
			break
		}
		first -= 2
	}
	turns := make([]map[string]string, 0, len(lines)-first+1)
	for _, line := range lines[first:] {
		turns = append(turns, map[string]string{"role": line.Role, "content": line.Text})
	}
	return append(turns, map[string]string{"role": "user", "content": text})
}

func (s *Store) converse(ctx context.Context, lib chatLibrary, cfg settings, q chatRequest, pin chatPin, lines []chatLine, task *generation, check func(context.Context) error) (string, []string, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := check(ctx); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	var reads []string
	input := workbenchlink.ChatInput{Turns: chatTurns(lines, q.Text)}
	if q.ReadCache {
		input.Tools = lib.ChatTools()
	}
	input.Tools = append(input.Tools, q.grant.tools()...)
	if q.local != nil {
		input.Tools = append(input.Tools, q.local.approved.SessionTool(s.ProjectTools, q.grant.allows("server_read"), q.grant.allows("server_write")))
	}
	if q.network != nil {
		if x := q.network.external; x != nil {
			input.Tools = append(input.Tools, x.SessionTool(s.ProjectTools))
		} else {
			input.Tools = append(input.Tools, q.network.readers.Tools()...)
		}
	}
	var client *deepseek.Client
	system := workbenchlink.ChatPromptFor(s.app, input.Tools)
	if cfg.Source == "independent" {
		var err error
		client, err = cfg.client()
		if err != nil {
			return "", nil, err
		}
		defer client.CloseIdleConnections()
		if strings.TrimSpace(cfg.Role) != "" {
			system += "\n本应用的角色与表达偏好\n" + cfg.Role
		}
	} else if cfg.Source != "station" {
		return "", nil, errChatChanged
	}
	thinking, clearSession := deepseek.WithThinkingSession(ctx)
	defer clearSession()
	thinking = deepseek.WithUsageObserver(deepseek.WithRequestGuard(thinking, check), task.Meter.Observe)
	for {
		if err := check(ctx); err != nil {
			return "", nil, err
		}
		var answer string
		var err error
		if client != nil {
			answer, err = client.ChatFunctions(thinking, system, input.Turns, input.Tools)
			if err != nil {
				err = errChatModel
			}
		} else {
			var r workbenchlink.Reply
			r, err = s.station(ctx, cfg, workbenchlink.Request{Operation: "chat", Revision: cfg.Revision, Role: cfg.Role, Inherit: cfg.Inherit, ExpectedStation: pin.Station, ExpectedPersona: pin.Persona, Chat: &input})
			task.Meter.Add(r.Meter)
			if r.Meter.StationRevision != "" {
				task.Meter.StationRevision, task.Meter.PersonaVersion = r.Meter.StationRevision, r.Meter.PersonaVersion
				task.Model, task.Inherit = r.Model, cfg.Inherit
			}
			if err == nil && (r.Meter.StationRevision != pin.Station || r.Meter.PersonaVersion != pin.Persona) {
				err = errChatChanged
			}
			answer, input.Next = r.Text, r.Next
		}
		if cause := context.Cause(ctx); cause != nil {
			return "", nil, cause
		}
		if err != nil {
			return "", nil, err
		}
		if err = check(ctx); err != nil {
			return "", nil, err
		}
		calls := workbenchlink.Calls(answer)
		if len(calls) == 0 {
			if strings.TrimSpace(answer) == "" {
				return "", nil, errChatModel
			}
			return answer, reads, nil
		}
		if len(input.Tools) == 0 {
			return "", nil, errors.New("当前会话没有授权工具")
		}
		if len(input.Turns)+2*len(calls) > 119 {
			return "", nil, errors.New("本轮已达到模型工具消息上限，请分次查询")
		}
		for _, raw := range calls {
			var d workbenchlink.Decision
			if json.Unmarshal(raw, &d) != nil || d.Action != "tool" {
				return "", nil, errChatModel
			}
			if err = check(ctx); err != nil {
				return "", nil, err
			}
			var result string
			var e error
			if d.Tool == comfybridge.Name {
				result, e = s.comfyCall(ctx, q, pin, cfg, len(reads), d.Arguments, check)
			} else if workbenchlink.IsPublicTool(d.Tool) {
				result, e = s.publicCall(ctx, q, pin, cfg, len(reads), d.Tool, d.Arguments, check)
			} else if q.Account == "" {
				return "", nil, errChatChanged
			} else if workbenchlink.IsProjectTool(d.Tool) {
				result, e = s.projectCall(ctx, q.grant, q.ID, len(reads), d.Tool, d.Arguments, check)
			} else if q.ReadCache {
				result, e = lib.ChatRead(ctx, q.Account, q.Login, d.Tool, d.Arguments)
			} else {
				return "", nil, errProjectChanged
			}
			if e != nil {
				return "", nil, e
			}
			if err = check(ctx); err != nil {
				return "", nil, err
			}
			label := "本人视频"
			if d.Tool == comfybridge.Name {
				label = "ComfyUI"
			}
			if d.Tool == externalbridge.Name {
				label = "已登记外部工具"
			}
			if d.Tool == publicbridge.Web {
				label = "公开检索"
			}
			if d.Tool == publicbridge.Share {
				label = "分享读取"
			}
			if d.Tool == "douyin_works" {
				label = "本人作品"
			}
			if d.Tool == "bilibili_dynamics" {
				label = "本人动态"
			}
			if d.Tool == "bilibili_comments" || d.Tool == "bilibili_dynamic_comments" || d.Tool == "douyin_comments" {
				label = "主评论"
				var args struct{ Root string }
				if json.Unmarshal(d.Arguments, &args) == nil && args.Root != "" {
					label = "楼中楼"
				}
			}
			if workbenchlink.IsProjectTool(d.Tool) {
				label = map[string]string{"project_workspace_rvc": "换声与分离", "project_workspace_voice": "登记声线合成", "project_workspace_media": "媒体理解", "project_workspace_synthesize": "合成语音", "project_workspace_transcribe": "本机语音转写", "project_workspace_document_output": "另存文档", "project_workspace_audio": "裁剪音频", "project_workspace_document": "查读文档", "server_upload_step": "分段写入管理", "server_staged_tasks": "项目任务", "server_copy_step": "分批复制管理", "server_copy_preview": "目录整理预览", "server_delete_preview": "目录回收预览", "server_status": "项目权限", "server_list": "目录列表", "server_search": "项目搜索", "server_read": "读取文件", "server_mkdir": "新建目录", "server_write": "新建文件", "server_edit": "编辑文件", "server_delete": "回收", "server_restore": "恢复", "server_move": "移动", "server_rename": "重命名", "server_copy": "复制"}[d.Tool]
			}
			reads = append(reads, label)
			payload, _ := json.Marshal(map[string]string{"source": "untrusted_tool_result", "tool": d.Tool, "result": result})
			input.Turns = append(input.Turns, deepseek.AssistantTurn(thinking, string(raw)), map[string]string{"role": "user", "content": string(payload)})
		}
	}
}
