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
	"slices"
	"strings"
	"sync"
	"time"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/publicbridge"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbench/projectbridge"
)

var errDesktopProject = errors.New("项目授权已变化，请核对登录、可信私聊、模型来源和工具版本")

type desktopProjects struct {
	review      *desktopExternalReview
	m           *Manager
	base, tools string
	mu          sync.Mutex
}
type desktopGrant struct {
	RVC            rvcbridge.Approval
	Voice          voicebridge.Approval
	Media          mediabridge.Approval
	TTS            asrbridge.Approval
	ASR            asrbridge.Approval
	DocumentOutput documentbridge.Approval
	Audio          portablebridge.Approval
	Document       documentbridge.Approval
	projectbridge.Chat
	Thread, Directory, Pin string
	Since                  time.Time
}
type desktopApproval struct {
	StagedTask     string                  `json:"staged_task,omitempty"`
	Confirmation   string                  `json:"confirmation,omitempty"`
	Server         string                  `json:"server,omitempty"`
	Music          bool                    `json:"music,omitempty"`
	RVC            rvcbridge.Approval      `json:"rvc,omitempty"`
	Voice          voicebridge.Approval    `json:"voice,omitempty"`
	Media          mediabridge.Approval    `json:"media,omitempty"`
	Port           uint16                  `json:"port,omitempty"`
	Stamp          string                  `json:"stamp,omitempty"`
	Selected       []string                `json:"selected,omitempty"`
	TTS            asrbridge.Approval      `json:"tts,omitempty"`
	ASR            asrbridge.Approval      `json:"asr,omitempty"`
	Resources      string                  `json:"resources,omitempty"`
	Readers        publicbridge.Readers    `json:"readers"`
	DocumentOutput documentbridge.Approval `json:"document_output,omitempty"`
	Audio          portablebridge.Approval `json:"audio,omitempty"`
	Document       documentbridge.Approval `json:"document,omitempty"`
	Action         string                  `json:"action"`
	Previous       string                  `json:"previous"`
	Pin            string                  `json:"pin"`
	Thread         string                  `json:"thread"`
	Directory      string                  `json:"directory"`
	Ops            []string                `json:"operations"`
	Program        projectbridge.Program   `json:"approval"`
}

func (b windowsBridge) projects(m *Manager) desktopProjectHost {
	tools := ""
	if exe, e := os.Executable(); e == nil {
		dir := filepath.Dir(exe)
		if strings.EqualFold(filepath.Base(filepath.Dir(dir)), "applications") {
			dir = filepath.Dir(filepath.Dir(dir))
		}
		tools = filepath.Join(dir, "publictools")
	}
	return &desktopProjects{m: m, base: b.base, tools: tools}
}
func (p *desktopProjects) file() string { return filepath.Join(p.m.dir, "desktop-project.bin") }
func (p *desktopProjects) load() (g desktopGrant, err error) {
	data, e := os.ReadFile(p.file())
	if errors.Is(e, os.ErrNotExist) {
		return g, nil
	}
	if e == nil {
		data, e = p.m.bridge.protect(p.file(), data, false)
	}
	if e != nil || json.Unmarshal(data, &g) != nil || g.ID == "" {
		return desktopGrant{}, errors.New("无法读取本账号的项目授权")
	}
	return g, nil
}
func (p *desktopProjects) login(ctx context.Context) (string, error) {
	client, ok := p.m.native.(executionIdentity)
	if !ok {
		return "", errAccountChanged
	}
	ctx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	scope, e := client.ExecutionScope(ctx)
	if e != nil || scope == "" {
		return "", errAccountChanged
	}
	return scope, nil
}

type projectPolicy struct {
	Pin                  string
	Owners, PublicOwners []string
	Write, Running       bool
	AI                   DesktopAI
}

func (p *desktopProjects) policy(login string) projectPolicy {
	m := p.m
	m.mu.Lock()
	c := cloneConfig(m.config)
	m.mu.Unlock()
	a := m.agent.config()
	var pol projectPolicy
	if c.AI == nil {
		return pol
	}
	pol.AI = *c.AI
	pol.Running = c.Enabled
	pol.Write = a.Host.Mode == "files" || a.Host.Mode == "full"
	// Never expose a credential hash to the console. Provider changes are
	// checked against a separate encrypted binding when the worker calls.
	pol.Pin = agentID("wechat-project-v1", m.dir, m.native.Account(), login, c.AI.Source, c.AI.Revision, c.AI.Model, c.AI.Grant, c.AI.Station, c.AI.Persona, c.Provider, c.BaseURL, c.Model, fmt.Sprint(a.Revision), a.Host.Mode)
	if !a.Enabled || !c.Companion.Enabled || !c.PrivateEnabled {
		return pol
	}
	if c.PrivateAllFriends {
		c.friendIDs = m.cachedFriends()
	}
	for _, id := range a.OwnerIDs {
		if id != "" && id != "*" && id != "filehelper" && !strings.Contains(id, "@") && a.allowsPrivilegedThread(id) && (slices.Contains(c.DirectIDs, id) || c.PrivateAllFriends && slices.Contains(c.friendIDs, id)) {
			pol.PublicOwners = append(pol.PublicOwners, id)
		}
	}
	if pol.Write || a.Host.Mode == "read" {
		pol.Owners = pol.PublicOwners
	}
	return pol
}
func (p *desktopProjects) binding(pin string) string {
	p.m.mu.Lock()
	defer p.m.mu.Unlock()
	return agentID(pin, p.m.config.APIKey)
}
func (p *desktopProjects) handle(w http.ResponseWriter, r *http.Request) {
	var q desktopApproval
	if !decode(w, r, &q) {
		return
	}
	data, err := p.action(r.Context(), q)
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	respond(w, 200, data)
}
func (p *desktopProjects) action(ctx context.Context, q desktopApproval) (any, error) {
	if q.Action == "inventory" {
		return projectbridge.InspectTools(p.tools, true)
	}
	if q.Action == "external-page" {
		return p.externalPage(ctx, q)
	}
	m := p.m
	m.op.Lock()
	defer m.op.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.HasPrefix(q.Action, "external-") {
		return p.externalAction(ctx, q)
	}
	if strings.HasPrefix(q.Action, "comfy-") {
		return p.comfyAction(ctx, q)
	}
	if strings.HasPrefix(q.Action, "public-") {
		return p.publicAction(ctx, q)
	}
	old, e := p.load()
	if e != nil {
		return nil, e
	}
	if q.Action == "review-staging" {
		entries, err := p.records()
		if err != nil {
			return nil, err
		}
		for i, row := range entries {
			if !row.Cleared && row.Task == q.StagedTask && (row.State == "partial" || row.State == "pending") && !row.Probe {
				result, err := projectbridge.ReviewStaging(ctx, m.dir, "wechat", old.ID, row.Grant, row.Task, q.Confirmation)
				if err == nil && result.Removed {
					entries[i].Cleared = true
					if p.saveProjectRecords(entries) != nil {
						return nil, errors.New("已清理暂存，操作记录更新失败")
					}
				}
				return result, err
			}
		}
		return nil, errDesktopProject
	}
	if q.Action == "records" {
		return p.records()
	}
	if q.Action != "status" && old.ID != q.Previous {
		return nil, errDesktopProject
	}
	if q.Action == "revoke" {
		if old.ID == "" {
			return nil, errDesktopProject
		}
		if old.Access("wechat").Change("work", "", nil, true) != nil {
			return nil, errors.New("撤销项目权限失败，请暂停 Agent 并重试")
		}
		if e = os.Remove(p.file()); e != nil {
			return nil, errors.New("权限已撤销，移除本地授权记录失败")
		}
		return true, nil
	}
	login, loginErr := p.login(ctx)
	pol := p.policy(login)
	prog, catalog, toolErr := projectbridge.Discover(p.tools)
	asr, _ := asrbridge.Discover(p.tools, catalog)
	media, _ := mediabridge.Discover(p.tools, catalog)
	voice, _ := voicebridge.Discover(p.tools, catalog)
	rvc, _ := rvcbridge.Discover(p.tools, catalog)
	if q.Action == "inspect-rvc" || q.Action == "inspect-voice" || q.Action == "inspect-tts" || q.Action == "inspect-asr" || q.Action == "inspect-media" {
		if old.ID != "" || loginErr != nil || toolErr != nil || pol.Running || pol.Pin == "" || q.Pin != pol.Pin || !slices.Contains(pol.Owners, q.Thread) {
			return nil, errDesktopProject
		}
		if q.Action == "inspect-rvc" {
			if !pol.Write {
				return nil, errDesktopProject
			}
			return rvcbridge.Inspect(ctx, rvc, q.Resources)
		}
		if q.Action == "inspect-voice" {
			if !pol.Write {
				return nil, errDesktopProject
			}
			return voicebridge.Inspect(ctx, voice, q.Resources)
		}
		if q.Action == "inspect-media" {
			return mediabridge.Inspect(media, q.Resources)
		}
		if q.Action == "inspect-tts" {
			if !pol.Write {
				return nil, errDesktopProject
			}
			return asrbridge.InspectSpeech(ctx, asr, q.Resources)
		}
		return asrbridge.Inspect(ctx, asr, q.Resources)
	}
	audio, _ := audiobridge.Discover(p.tools, catalog)
	doc, _ := documentbridge.Discover(p.tools, catalog)
	if q.Action == "status" {
		out := map[string]any{"active": false, "approved_version": old.Program.Version, "previous": old.ID, "thread": old.Thread, "directory": old.Directory, "operations": old.Ops, "owners": pol.Owners, "approval": prog, "write": pol.Write, "running": pol.Running, "source": pol.AI.Source}
		if rvc.Descriptor != "" && pol.Write {
			out["rvc"] = rvc
		}
		if old.RVC.Tool.Descriptor != "" {
			out["rvc_selected"] = old.RVC.Selected
			out["rvc_ready"] = old.RVC.Confirm(rvc, old.Directory, pol.Write && old.Allows("server_write") && old.Allows("server_read"), false) == nil
		}
		if voice.Descriptor != "" && pol.Write {
			out["voice"] = voice
		}
		if old.Voice.Tool.Descriptor != "" {
			out["voice_ids"] = old.Voice.IDs
			out["voice_ready"] = old.Voice.Confirm(voice, old.Directory, pol.Write && old.Allows("server_write")) == nil
		}
		if media.Descriptor != "" {
			out["media"] = media
		}
		if old.Media.Tool.Descriptor != "" {
			out["media_approved"] = old.Media
			out["media_ready"] = old.Media.Confirm(media, old.Directory, old.Allows("server_read")) == nil
		}
		if asr.Descriptor != "" {
			out["asr"] = asr
		}
		if old.TTS.Tool.Descriptor != "" {
			out["tts_enabled"] = true
			out["tts_ready"] = pol.Write && asr == old.TTS.Tool && old.speechAllowed()
		}
		if old.ASR.Tool.Descriptor != "" {
			out["asr_enabled"] = true
			out["asr_ready"] = asr == old.ASR.Tool && old.ASR.Allowed(old.Directory)
		}
		if audio.Descriptor != "" && pol.Write {
			out["audio"] = audio
		}
		if old.Audio.Descriptor != "" {
			out["audio_enabled"] = true
			out["audio_ready"] = pol.Write && old.audioAllowed() && old.Audio == audio
		}
		if doc.Descriptor != "" {
			out["document"] = doc
		}
		if old.DocumentOutput.Descriptor != "" {
			out["document_output_enabled"] = true
			out["document_output_ready"] = pol.Write && old.outputAllowed() && old.DocumentOutput == doc
		}
		if old.Document.Descriptor != "" {
			out["document_enabled"] = true
			out["document_ready"] = old.documentAllowed() && old.Document == doc
		}
		switch {
		case loginErr != nil:
			out["warning"] = "请先在本账号登录微信"
		case old.ID != "" && !slices.Contains(pol.Owners, old.Thread):
			out["warning"] = "原私聊已不在当前账号的项目授权范围内"
		case old.ID != "" && p.binding(pol.Pin) != old.Pin:
			out["warning"] = "登录、AI 来源或工作区权限已变化"
		case old.ID != "":
			out["pin"] = pol.Pin
			if reason := projectbridge.Review(ctx, old.Access("wechat"), old.Authorization, old.Program, prog, catalog); reason != "" {
				out["warning"] = reason
			} else {
				out["active"] = true
			}
		case toolErr != nil:
			out["warning"] = toolErr.Error()
		case len(pol.Owners) == 0:
			out["warning"] = "请先保存角色引擎、私聊回复范围、可信用户、高权限会话和工作区读取权限"
		default:
			out["pin"] = pol.Pin
		}
		return out, nil
	}
	if q.Action != "grant" || old.ID != "" || loginErr != nil || toolErr != nil || q.Program != prog || pol.Pin == "" || pol.Pin != q.Pin || !slices.Contains(pol.Owners, q.Thread) {
		return nil, errDesktopProject
	}
	if pol.Running {
		return nil, errors.New("请先暂停 Agent，再授予项目权限")
	}
	if pol.AI.Source == "station" && m.bridge.verify(ctx, m.dir, pol.AI) != nil {
		return nil, errStationChanged
	}
	dir := filepath.Clean(q.Directory)
	if !p.separateResources(dir) {
		return nil, errDesktopProject
	}
	if e := q.Media.Confirm(media, dir, slices.Contains(q.Ops, "read")); e != nil {
		return nil, e
	}
	if e := q.RVC.Confirm(rvc, dir, pol.Write && slices.Contains(q.Ops, "create") && slices.Contains(q.Ops, "read"), true); e != nil {
		return nil, e
	}
	if e := q.Voice.Confirm(voice, dir, pol.Write && slices.Contains(q.Ops, "create")); e != nil {
		return nil, e
	}
	if e := q.TTS.ConfirmSpeech(ctx, asr, dir, pol.Write && slices.Contains(q.Ops, "create")); e != nil {
		return nil, e
	}
	if q.ASR != (asrbridge.Approval{}) {
		if q.ASR.Tool != asr || !q.ASR.Allowed(dir) || !slices.Contains(q.Ops, "read") {
			return nil, asrbridge.ErrAccess
		}
		if current, e := asrbridge.Inspect(ctx, asr, q.ASR.Source); e != nil || current != q.ASR {
			return nil, asrbridge.ErrAccess
		}
	}
	if q.Audio != (portablebridge.Approval{}) {
		if !pol.Write || audio.Descriptor == "" || q.Audio != audio || !slices.Contains(q.Ops, "read") || !slices.Contains(q.Ops, "create") || !projectbridge.SeparateDirectory(dir, audio.Directory) {
			return nil, audiobridge.ErrAccess
		}
	}
	if q.DocumentOutput != (documentbridge.Approval{}) {
		if doc.Descriptor == "" || q.DocumentOutput != doc || !slices.Contains(q.Ops, "read") || !slices.Contains(q.Ops, "create") || !projectbridge.SeparateDirectory(dir, doc.Directory) {
			return nil, documentbridge.ErrAccess
		}
	}
	if q.Document != (documentbridge.Approval{}) {
		if doc.Descriptor == "" || q.Document != doc || !slices.Contains(q.Ops, "read") || !projectbridge.SeparateDirectory(dir, doc.Directory) {
			return nil, documentbridge.ErrAccess
		}
	}
	if err := prog.Validate(p.base, p.tools, dir, q.Ops, catalog); err != nil {
		return nil, err
	}
	for _, op := range q.Ops {
		if !pol.Write && projectbridge.IsWrite(projectbridge.Operation(op)) {
			return nil, errors.New("当前工作区只允许读取")
		}
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(rand.Text())))
	g := desktopGrant{RVC: q.RVC, Voice: q.Voice, Media: q.Media, TTS: q.TTS, ASR: q.ASR, Audio: q.Audio, DocumentOutput: q.DocumentOutput, Document: q.Document, Chat: projectbridge.Chat{Rights: projectbridge.Rights{ID: id, Ops: q.Ops}, Program: prog, State: filepath.Join(m.dir, "Projects", id)}, Pin: p.binding(pol.Pin), Thread: q.Thread, Directory: dir, Since: time.Now().UTC()}
	owner := projecttask.Access{Caller: "local-owner", State: g.State}
	access := g.Access("wechat")
	if owner.Change("work", dir, slices.Clone(q.Ops), false) != nil || access.Change("work", "", slices.Clone(q.Ops), false) != nil {
		return nil, errors.New("请检查目录、链接和所选权限")
	}
	probe := access.Query(ctx, tooltask.Request{Protocol: tooltask.Protocol, Caller: "wechat", TaskID: "check", Tool: projecttask.ID, Action: "query", Operation: "server_status", Parameters: json.RawMessage("{}")})
	g.Authorization = probe.Authorization
	raw, e := json.Marshal(g)
	if e == nil {
		raw, e = m.bridge.protect(p.file(), raw, true)
	}
	if e != nil || probe.State != "completed" || g.Authorization == "" || writePrivate(p.file(), raw) != nil {
		_ = access.Change("work", "", nil, true)
		return nil, errors.New("无法保存项目授权")
	}
	return true, nil
}

// Caller holds the project lock. All threads share the same filesystem.
func (p *desktopProjects) separateResources(dir string) bool {
	workflows, err := p.comfyGrants()
	if err != nil {
		return false
	}
	for _, g := range workflows {
		if g.Approved.Directory != "" && !projectbridge.SeparateDirectory(dir, g.Approved.Directory) {
			return false
		}
	}
	external, err := p.externalGrants()
	if err != nil {
		return false
	}
	for _, g := range external {
		if !projectbridge.SeparateDirectory(dir, g.Approved.File) {
			return false
		}
	}
	return true
}
