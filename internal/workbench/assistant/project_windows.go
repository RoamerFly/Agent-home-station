package assistant

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"

	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbench/projectbridge"
)

const projectRecord = "chat-project.bin"

var errProjectChanged = errors.New("项目授权已变化，请退出项目会话后重新核对")
var errProjectTool = projectbridge.ErrTool

type projectProgram = projectbridge.Program
type projectGrant struct {
	RVC                     rvcbridge.Approval
	Voice                   voicebridge.Approval
	Media                   mediabridge.Approval
	TTS                     asrbridge.Approval
	ASR                     asrbridge.Approval
	DocumentOutput          documentbridge.Approval
	Audio                   portablebridge.Approval
	Document                documentbridge.Approval
	Program                 projectProgram
	Directory               string
	History                 string
	ID, Base, Authorization string
	Pin                     chatPin
	Revision                string
	Ops                     []string
}
type projectRequest struct {
	StagedTask     string                  `json:"staged_task,omitempty"`
	Confirmation   string                  `json:"confirmation,omitempty"`
	RVC            rvcbridge.Approval      `json:"rvc,omitempty"`
	Voice          voicebridge.Approval    `json:"voice,omitempty"`
	Media          mediabridge.Approval    `json:"media,omitempty"`
	TTS            asrbridge.Approval      `json:"tts,omitempty"`
	ASR            asrbridge.Approval      `json:"asr,omitempty"`
	Resources      string                  `json:"resources,omitempty"`
	DocumentOutput documentbridge.Approval `json:"document_output,omitempty"`
	Audio          portablebridge.Approval `json:"audio,omitempty"`
	Document       documentbridge.Approval `json:"document,omitempty"`
	Action         string                  `json:"action"`
	Account        string                  `json:"account"`
	Login          string                  `json:"login"`
	Revision       string                  `json:"revision"`
	ReadCache      bool                    `json:"read_cache"`
	Scope          string                  `json:"scope"`
	Project        string                  `json:"project"`
	Directory      string                  `json:"directory"`
	Ops            []string                `json:"operations"`
	Program        projectProgram          `json:"approval"`
	Before         string                  `json:"before"`
	Replacement    string                  `json:"replacement,omitempty"`
}

func (s *Store) projectProgram() (projectProgram, pluginhost.ToolCatalog, error) {
	return projectbridge.Discover(s.ProjectTools)
}

func (s *Store) projectAccess(g projectGrant) projecttask.Access {
	return projecttask.Access{State: filepath.Join(s.dir, "Projects", g.ID), Caller: s.app, Session: g.ID}
}

func (s *Store) projectVersion(ctx context.Context, g projectGrant) (string, error) {
	v, err := projectbridge.WorkVersion(ctx, s.projectAccess(g))
	if err != nil {
		return "", errProjectChanged
	}
	return v, nil
}

// A dialog may replace only the grant it inspected. A different login or
// model scope must not learn the previous grant ID, paths or selected tools.
func (g projectGrant) replacement() string {
	if g.ID == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("replace-project:"+g.ID)))
}

func (s *Store) separateResources(dir string) bool {
	if c := s.comfy.Load(); c != nil && c.approved.Directory != "" && !projectbridge.SeparateDirectory(dir, c.approved.Directory) {
		return false
	}
	if n := s.public.Load(); n != nil && n.external != nil && !projectbridge.SeparateDirectory(dir, n.external.File) {
		return false
	}
	return true
}

func (s *Store) separateFromProject(path string) bool {
	var live projectGrant
	return s.record(projectRecord, &live, nil) == nil && (live.ID == "" || projectbridge.SeparateDirectory(live.Directory, path))
}

func (s *Store) projectCurrent(ctx context.Context, g projectGrant) error {
	if !s.separateResources(g.Directory) {
		return errProjectChanged
	}
	var live projectGrant
	if ctx.Err() != nil || s.record(projectRecord, &live, nil) != nil || live.ID != g.ID || live.Directory != g.Directory || live.History != g.History || live.Pin != g.Pin || live.Base != g.Base || live.Program != g.Program || live.RVC != g.RVC || live.Voice != g.Voice || live.Media != g.Media || live.TTS != g.TTS || live.ASR != g.ASR || live.Audio != g.Audio || live.DocumentOutput != g.DocumentOutput || live.Document != g.Document || live.Authorization != g.Authorization || !slices.Equal(live.Ops, g.Ops) {
		return errProjectChanged
	}
	v, e := s.projectVersion(ctx, g)
	if e != nil || v != g.Authorization {
		return errProjectChanged
	}
	return nil
}

func (s *Store) projectSession(ctx context.Context, base, token string) (projectGrant, string, error) {
	var g projectGrant
	if token == "" {
		return g, base, nil
	}
	if !sessionDigest.MatchString(token) || s.record(projectRecord, &g, nil) != nil || g.ID != token || g.Base != base || s.projectCurrent(ctx, g) != nil {
		return projectGrant{}, "", errProjectChanged
	}
	p, catalog, e := s.projectProgram()
	if e != nil || p != g.Program || !projectbridge.SeparatePackages(g.Directory, catalog) {
		return projectGrant{}, "", errProjectTool
	}
	if g.RVC.Tool.Descriptor != "" {
		tool, _ := rvcbridge.Discover(s.ProjectTools, catalog)
		if e := g.RVC.Confirm(tool, g.Directory, g.allows(rvcbridge.Name), false); e != nil {
			return projectGrant{}, "", e
		}
	}
	if g.Voice.Tool.Descriptor != "" {
		tool, _ := voicebridge.Discover(s.ProjectTools, catalog)
		if e := g.Voice.Confirm(tool, g.Directory, g.allows(voicebridge.Name)); e != nil {
			return projectGrant{}, "", e
		}
	}
	if g.Media.Tool.Descriptor != "" {
		tool, _ := mediabridge.Discover(s.ProjectTools, catalog)
		if g.Media.Confirm(tool, g.Directory, g.allows(mediabridge.Name)) != nil {
			return projectGrant{}, "", mediabridge.ErrAccess
		}
	}
	if g.TTS.Tool.Descriptor != "" {
		tool, _ := asrbridge.Discover(s.ProjectTools, catalog)
		if !g.allows(asrbridge.SpeechName) || tool != g.TTS.Tool {
			return projectGrant{}, "", asrbridge.ErrAccess
		}
	}
	if g.ASR.Tool.Descriptor != "" {
		tool, _ := asrbridge.Discover(s.ProjectTools, catalog)
		if !g.allows(asrbridge.Name) || g.ASR.Tool != tool {
			return projectGrant{}, "", asrbridge.ErrAccess
		}
	}
	if g.Audio.Descriptor != "" {
		audio, _ := audiobridge.Discover(s.ProjectTools, catalog)
		if !g.allows(audiobridge.Name) || audio != g.Audio {
			return projectGrant{}, "", audiobridge.ErrAccess
		}
	}
	if g.DocumentOutput.Descriptor != "" {
		doc, _ := documentbridge.Discover(s.ProjectTools, catalog)
		if !g.allows(documentbridge.OutputName) || doc != g.DocumentOutput {
			return projectGrant{}, "", documentbridge.ErrAccess
		}
	}
	if g.Document.Descriptor != "" {
		doc, _ := documentbridge.Discover(s.ProjectTools, catalog)
		if !g.allows(documentbridge.Name) || doc != g.Document {
			return projectGrant{}, "", documentbridge.ErrAccess
		}
	}
	return g, fmt.Sprintf("%x", sha256.Sum256([]byte(base+":"+g.ID))), nil
}

func (s *Store) registerProjects(mux *http.ServeMux, lib chatLibrary) {
	mux.HandleFunc("POST /api/chat/project", func(w http.ResponseWriter, r *http.Request) {
		var q projectRequest
		r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
		if !readRequest(r, &q) {
			http.Error(w, "授权参数无效", 400)
			return
		}
		data, err := s.projectAction(r.Context(), lib, q)
		respond(w, data, err)
	})
}

// This endpoint is an explicit local owner action. Neither paths nor caller,
// session, capability approvals or program selection come from the model.
func (s *Store) projectAction(ctx context.Context, lib chatLibrary, q projectRequest) (any, error) {
	var live projectGrant
	if q.Action == "revoke" {
		// Revocation must work even after the station disconnects or the tool is removed.
		if !sessionDigest.MatchString(q.Project) {
			return nil, errProjectChanged
		}
		err := s.record(projectRecord, &live, func() error {
			if q.Project != live.ID {
				return errProjectChanged
			}
			if s.projectAccess(live).Change("work", "", nil, true) != nil {
				return errProjectChanged
			}
			live = projectGrant{}
			return nil
		})
		return map[string]bool{"revoked": err == nil}, err
	}
	owner, e := resolveChatOwner(lib, q.Account, q.Login)
	if e != nil || owner == "" || q.Login == "" || !lib.ChatAccount(owner, q.Login) {
		return nil, errChatChanged
	}
	history := fmt.Sprintf("project-log-%x.bin", sha256.Sum256([]byte(s.app+"\x00"+owner+"\x00"+q.Login)))
	if q.Action == "review-staging" {
		var entries []projectEntry
		if s.record(history, &entries, nil) != nil || s.record(projectRecord, &live, nil) != nil {
			return nil, errProjectChanged
		}
		for _, row := range entries {
			if !row.Cleared && row.Task == q.StagedTask && (row.State == "partial" || row.State == "pending") && !row.Probe {
				result, err := projectbridge.ReviewStaging(ctx, s.dir, s.app, live.ID, row.Grant, row.Task, q.Confirmation)
				if err == nil && result.Removed {
					var updated []projectEntry
					if s.record(history, &updated, func() error {
						for i := range updated {
							if updated[i].Task == row.Task && updated[i].Grant == row.Grant {
								updated[i].Cleared = true
								return nil
							}
						}
						return errProjectChanged
					}) != nil {
						return nil, errors.New("已清理暂存，操作记录更新失败")
					}
				}
				return result, err
			}
		}
		return nil, errProjectChanged
	}
	if q.Action == "records" {
		if s.record(projectRecord, &live, nil) != nil {
			return nil, errProjectChanged
		}
		if live.History != history {
			live.ID = ""
		}
		return s.projectRecords(history, q.Before, live.ID)
	}
	cfg, e := s.read()
	if e != nil || cfg.Revision == "" || cfg.Revision != q.Revision {
		return nil, errChatChanged
	}
	// Local review and revocation must survive a missing tool or a disconnected station.
	if q.Action == "saved" {
		if e := s.record(projectRecord, &live, nil); e != nil {
			return nil, e
		}
		if live.ID == "" || live.History != history || live.Revision != cfg.Revision || q.Project != "" && live.ID != q.Project {
			return map[string]any{}, nil
		}
		p, catalog, _ := s.projectProgram()
		return map[string]any{"previous": live.ID, "directory": live.Directory, "operations": live.Ops, "version": live.Program.Version, "reason": projectbridge.Review(ctx, s.projectAccess(live), live.Authorization, live.Program, p, catalog)}, nil
	}
	pin, e := s.chatIdentity(ctx, cfg)
	if e != nil {
		return nil, e
	}
	base := chatScope(s.app, owner, q.Login, cfg.Source, cfg.Revision, pin, q.ReadCache)
	if base != q.Scope {
		return nil, errChatChanged
	}
	p, catalog, e := s.projectProgram()
	if e != nil {
		return nil, e
	}
	asr, _ := asrbridge.Discover(s.ProjectTools, catalog)
	media, _ := mediabridge.Discover(s.ProjectTools, catalog)
	voice, _ := voicebridge.Discover(s.ProjectTools, catalog)
	rvc, _ := rvcbridge.Discover(s.ProjectTools, catalog)
	if q.Action == "inspect-rvc" {
		return rvcbridge.Inspect(ctx, rvc, q.Resources)
	}
	if q.Action == "inspect-voice" {
		return voicebridge.Inspect(ctx, voice, q.Resources)
	}
	if q.Action == "inspect-media" {
		return mediabridge.Inspect(media, q.Resources)
	}
	if q.Action == "inspect-tts" {
		return asrbridge.InspectSpeech(ctx, asr, q.Resources)
	}
	if q.Action == "inspect-asr" {
		return asrbridge.Inspect(ctx, asr, q.Resources)
	}
	doc, _ := documentbridge.Discover(s.ProjectTools, catalog)
	audio, _ := audiobridge.Discover(s.ProjectTools, catalog)
	if q.Action == "inspect" {
		out := map[string]any{"approval": p}
		if rvc.Descriptor != "" {
			out["rvc"] = rvc
		}
		if voice.Descriptor != "" {
			out["voice"] = voice
		}
		if media.Descriptor != "" {
			out["media"] = media
		}
		if asr.Descriptor != "" {
			out["asr"] = asr
		}
		if audio.Descriptor != "" {
			out["audio"] = audio
		}
		if doc.Descriptor != "" {
			out["document"] = doc
		}
		if e = s.record(projectRecord, &live, nil); e != nil {
			return nil, e
		}
		out["replacement"] = live.replacement()
		if live.ID != "" && live.Base == base && live.History == history && live.Revision == cfg.Revision {
			out["previous"] = live.ID
			out["directory"] = live.Directory
			out["operations"] = live.Ops
			out["version"] = live.Program.Version
			if reason := projectbridge.Review(ctx, s.projectAccess(live), live.Authorization, live.Program, p, catalog); reason != "" {
				out["reason"] = reason
				return out, nil
			}
			if live.RVC.Tool.Descriptor != "" {
				out["rvc_previous"] = live.RVC
				out["rvc_changed"] = live.RVC.Confirm(rvc, live.Directory, live.allows(rvcbridge.Name), false) != nil
			}
			if live.Voice.Tool.Descriptor != "" {
				out["voice_previous"] = live.Voice
				out["voice_changed"] = live.Voice.Confirm(voice, live.Directory, live.allows(voicebridge.Name)) != nil
			}
			if live.Media.Tool.Descriptor != "" {
				out["media_previous"] = live.Media
				out["media_changed"] = live.Media.Confirm(media, live.Directory, live.allows(mediabridge.Name)) != nil
			}
			out["tts_enabled"] = live.TTS.Tool.Descriptor != ""
			out["tts_changed"] = live.TTS.Tool.Descriptor != "" && live.TTS.Tool != asr
			out["tts_source"] = live.TTS.Source
			out["asr_enabled"] = live.ASR.Tool.Descriptor != ""
			out["asr_changed"] = live.ASR.Tool.Descriptor != "" && live.ASR.Tool != asr
			out["asr_source"] = live.ASR.Source
			out["audio_enabled"] = live.Audio.Descriptor != ""
			out["audio_changed"] = live.Audio.Descriptor != "" && live.Audio != audio
			out["document_enabled"] = live.Document.Descriptor != ""
			out["document_output_enabled"] = live.DocumentOutput.Descriptor != ""
			out["document_changed"] = live.DocumentOutput.Descriptor != "" && live.DocumentOutput != doc || live.Document.Descriptor != "" && live.Document != doc
		}
		return out, nil
	}
	if q.Action != "grant" || q.Program != p || !filepath.IsAbs(q.Directory) || len(q.Ops) == 0 {
		return nil, errProjectChanged
	}
	dir := filepath.Clean(q.Directory)
	if !s.separateResources(dir) {
		return nil, errProjectChanged
	}
	if err := q.RVC.Confirm(rvc, dir, slices.Contains(q.Ops, "read") && slices.Contains(q.Ops, "create"), true); err != nil {
		return nil, err
	}
	if err := q.Voice.Confirm(voice, dir, slices.Contains(q.Ops, "create")); err != nil {
		return nil, err
	}
	if err := q.Media.Confirm(media, dir, slices.Contains(q.Ops, "read")); err != nil {
		return nil, err
	}
	if err := q.TTS.ConfirmSpeech(ctx, asr, dir, slices.Contains(q.Ops, "create")); err != nil {
		return nil, err
	}
	if q.ASR != (asrbridge.Approval{}) {
		if q.ASR.Tool != asr || !slices.Contains(q.Ops, "read") || !q.ASR.Allowed(dir) {
			return nil, asrbridge.ErrAccess
		}
		if verified, e := asrbridge.Inspect(ctx, asr, q.ASR.Source); e != nil || verified != q.ASR {
			return nil, asrbridge.ErrAccess
		}
	}
	if q.Audio != (portablebridge.Approval{}) {
		if audio.Descriptor == "" || audio != q.Audio || !slices.Contains(q.Ops, "read") || !slices.Contains(q.Ops, "create") || !projectbridge.SeparateDirectory(dir, audio.Directory) {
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
	if e = p.Validate(s.base, s.ProjectTools, dir, q.Ops, catalog); e != nil {
		return nil, e
	}
	if !lib.ChatAccount(owner, q.Login) {
		return nil, errChatChanged
	}
	g := projectGrant{RVC: q.RVC, Voice: q.Voice, Media: q.Media, TTS: q.TTS, ASR: q.ASR, Program: p, Audio: q.Audio, DocumentOutput: q.DocumentOutput, Document: q.Document, Directory: dir, History: history, Base: base, Pin: pin, Revision: cfg.Revision, ID: fmt.Sprintf("%x", sha256.Sum256([]byte(rand.Text()))), Ops: q.Ops}
	access := s.projectAccess(g)
	local := projecttask.Access{Caller: "local-owner", State: access.State}
	if local.Change("work", dir, slices.Clone(q.Ops), false) != nil || access.Change("work", "", slices.Clone(q.Ops), false) != nil {
		return nil, errors.New("无法授权，请检查目录、链接和权限选择")
	}
	g.Authorization, e = s.projectVersion(ctx, g)
	if e == nil {
		e = s.record(projectRecord, &live, func() error {
			if q.Replacement != live.replacement() {
				return errors.New("项目授权已在其他窗口变化，请重新打开项目文件核对")
			}
			if live.ID != "" && s.projectAccess(live).Change("work", "", nil, true) != nil {
				return errProjectChanged
			}
			live = g
			return nil
		})
	}
	if e != nil {
		_ = access.Change("work", "", nil, true)
		return nil, e
	}
	return map[string]string{"project": g.ID}, nil
}

func (s *Store) projectCall(ctx context.Context, g projectGrant, turn string, ordinal int, op string, params json.RawMessage, check func(context.Context) error) (string, error) {
	if g.ID == "" || !g.allows(op) || check(ctx) != nil {
		return "", errProjectChanged
	}
	p, catalog, err := s.projectProgram()
	if err != nil || p != g.Program || !projectbridge.SeparatePackages(g.Directory, catalog) {
		return "", errProjectTool
	}
	chat := projectbridge.Chat{Rights: g.rights(), State: s.projectAccess(g).State, Authorization: g.Authorization, Program: p}
	validate := func(ctx context.Context) error {
		if e := check(ctx); e != nil {
			return e
		}
		if !g.allows(op) {
			return errProjectChanged
		}
		now, current, e := s.projectProgram()
		if e != nil || now != g.Program || !projectbridge.SeparatePackages(g.Directory, current) {
			return errProjectTool
		}
		if op == mediabridge.Name {
			if a, _ := mediabridge.Discover(s.ProjectTools, current); a != g.Media.Tool {
				return mediabridge.ErrAccess
			}
		}
		if op == rvcbridge.Name {
			a, _ := rvcbridge.Discover(s.ProjectTools, current)
			if a != g.RVC.Tool {
				return rvcbridge.ErrAccess
			}
		}
		if op == voicebridge.Name {
			a, _ := voicebridge.Discover(s.ProjectTools, current)
			if a != g.Voice.Tool {
				return voicebridge.ErrAccess
			}
		}
		if op == asrbridge.SpeechName {
			if a, _ := asrbridge.Discover(s.ProjectTools, current); a != g.TTS.Tool {
				return asrbridge.ErrAccess
			}
		}
		if op == asrbridge.Name {
			if a, _ := asrbridge.Discover(s.ProjectTools, current); a != g.ASR.Tool {
				return asrbridge.ErrAccess
			}
		}
		if op == audiobridge.Name {
			a, _ := audiobridge.Discover(s.ProjectTools, current)
			if a != g.Audio {
				return audiobridge.ErrAccess
			}
		}
		if op == documentbridge.Name || op == documentbridge.OutputName {
			doc, _ := documentbridge.Discover(s.ProjectTools, current)
			if op == documentbridge.Name && doc != g.Document || op == documentbridge.OutputName && doc != g.DocumentOutput {
				return documentbridge.ErrAccess
			}
		}
		cfg, e := s.read()
		if e != nil {
			return errChatChanged
		}
		pin, e := s.chatIdentity(ctx, cfg)
		if e != nil {
			return errChatChanged
		}
		if cfg.Revision != g.Revision || pin != g.Pin {
			return errChatChanged
		}
		return check(ctx)
	}
	if op == mediabridge.Name {
		a, pkg := mediabridge.Discover(s.ProjectTools, catalog)
		if a != g.Media.Tool {
			return "", mediabridge.ErrAccess
		}
		in := portablebridge.Input{Access: s.projectAccess(g), Version: g.Authorization, Root: "work", Validate: validate, Watch: check}
		return mediabridge.Invoke(ctx, g.Media, pkg, in, params)
	}
	if op == asrbridge.Name {
		a, pkg := asrbridge.Discover(s.ProjectTools, catalog)
		if a != g.ASR.Tool {
			return "", asrbridge.ErrAccess
		}
		in := portablebridge.Input{Access: s.projectAccess(g), Version: g.Authorization, Root: "work", Validate: validate, Watch: check}
		return asrbridge.Invoke(ctx, g.ASR, pkg, in, params)
	}
	if op == documentbridge.Name {
		doc, pkg := documentbridge.Discover(s.ProjectTools, catalog)
		if doc != g.Document {
			return "", documentbridge.ErrAccess
		}
		return pkg.Invoke(ctx, s.projectAccess(g), g.Authorization, "work", doc.Python, params, validate, check)
	}
	log := func(req tooltask.Request, receipt *tooltask.Receipt) error {
		return s.logProjectChange(g, req, receipt)
	}
	save := func(path string, src io.Reader, size int64, digest string) (string, error) {
		productTurn := turn
		// Multiple stems from a single call must never share a write task or upload.
		if op == rvcbridge.Name {
			productTurn += "/rvc/" + path
		}
		return chat.CreateProduct(ctx, s.app, s.ProjectTools, catalog, productTurn, ordinal, path, src, size, digest, validate, log)
	}
	if op == rvcbridge.Name {
		a, pkg := rvcbridge.Discover(s.ProjectTools, catalog)
		if a != g.RVC.Tool {
			return "", rvcbridge.ErrAccess
		}
		in := portablebridge.Input{Access: s.projectAccess(g), Version: g.Authorization, Root: "work", Validate: validate, Watch: check}
		return rvcbridge.Invoke(ctx, g.RVC, g.Directory, pkg, in, params, save)
	}
	if op == voicebridge.Name {
		a, pkg := voicebridge.Discover(s.ProjectTools, catalog)
		if a != g.Voice.Tool {
			return "", voicebridge.ErrAccess
		}
		return voicebridge.Synthesize(ctx, g.Voice, g.Directory, pkg, portablebridge.Input{Validate: validate, Watch: check}, params, save)
	}
	if op == asrbridge.SpeechName {
		a, pkg := asrbridge.Discover(s.ProjectTools, catalog)
		if a != g.TTS.Tool {
			return "", asrbridge.ErrAccess
		}
		in := portablebridge.Input{Validate: validate, Watch: check}
		return asrbridge.Synthesize(ctx, g.TTS, pkg, in, params, save)
	}
	if op == documentbridge.OutputName {
		doc, pkg := documentbridge.Discover(s.ProjectTools, catalog)
		if doc != g.DocumentOutput {
			return "", documentbridge.ErrAccess
		}
		in := portablebridge.Input{Access: s.projectAccess(g), Version: g.Authorization, Root: "work", Python: doc.Python, Validate: validate, Watch: check}
		return pkg.Output(ctx, in, params, save)
	}
	if op == audiobridge.Name {
		audio, pkg := audiobridge.Discover(s.ProjectTools, catalog)
		if audio != g.Audio {
			return "", audiobridge.ErrAccess
		}
		in := portablebridge.Input{Access: s.projectAccess(g), Version: g.Authorization, Root: "work", Python: audio.Python, Validate: validate, Watch: check}
		return audiobridge.Invoke(ctx, pkg, in, params, save)
	}
	if op == "server_staged_tasks" {
		var rows []projectEntry
		if s.record(g.History, &rows, nil) != nil {
			return "", errProjectChanged
		}
		var records []projectbridge.StageRecord
		for _, r := range rows {
			if r.Grant == g.ID && !r.Cleared {
				records = append(records, projectbridge.StageRecord{Stage: r.Stage, Task: r.Task, Operation: r.Operation, Path: r.Path, State: r.State, Progress: r.Progress, Probe: r.Probe})
			}
		}
		return chat.Tasks(ctx, s.app, params, records, g.tools(), validate)
	}
	return chat.Invoke(ctx, s.app, s.ProjectTools, catalog, turn, ordinal, op, params, validate, log)
}
