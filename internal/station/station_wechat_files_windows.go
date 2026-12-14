package station

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"wechat-bot/internal/asrbridge"
	"wechat-bot/internal/audiobridge"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/voicebridge"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/projecttask"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/workbench/projectbridge"
	"wechat-bot/internal/workspacefs"
)

func wechatFileRight(op string) bool {
	return projectbridge.IsWrite(op) && projectbridge.Operation(stationRight("0.1.21", op)) == op
}

type wechatFiles struct {
	rvc          rvcbridge.Approval
	voice        voicebridge.Approval
	media        mediabridge.Approval
	tts          asrbridge.Approval
	asr          asrbridge.Approval
	output       *discoveredToolPackage
	outputPython string
	audio        *discoveredToolPackage
	audioPython  string
	document     *discoveredToolPackage
	python       string
	projectbridge.Chat
	evidence        *wechatProjectGrant
	owner, dir, pin string
	account         *wechatFiles
}

// A package approval alone never grants a conversation. Reconstruct the
// effective rights from the live owner, message and per-thread policy.
func (t *stationAttachmentTools) wechatFiles(ctx context.Context) (*wechatFiles, error) {
	s := t.projects
	in := t.trace
	if s == nil || t.projectScope == nil || in.Channel != "wechat" || in.OriginThread != "" || in.RecoveryPrivacy != nil || in.ReplayNonce != "" || in.SilentExecution || ctx.Err() != nil {
		return nil, errWechatProject
	}
	a, e := s.readProjectApproval()
	if e != nil || a.WechatSince == "" || a.Targets["wechat"] != a.WechatSince {
		return nil, errWechatProject
	}
	since, e := time.Parse(time.RFC3339Nano, a.WechatSince)
	sent, err := time.Parse(time.RFC3339Nano, in.MessageTime)
	if e != nil || err != nil || !sent.After(since) {
		return nil, errWechatProject
	}
	g, e := t.wechatFileGrant(ctx, true)
	if e != nil {
		return nil, e
	}
	_, owner := s.projectOwner()
	if owner == "" || owner != a.Owner {
		return nil, errWechatProject
	}
	build, path := s.currentProjectBuild()
	if build == nil || *build != a.Build {
		return nil, errWechatProject
	}
	ops := []string{"list", "read", "search"}
	if t.scopeAllowed(in, t.projectScope.write) {
		for _, op := range a.Writes["wechat"] {
			if !wechatFileRight(op) || !build.permits(op) {
				return nil, errWechatProject
			}
			ops = append(ops, stationRight(build.Version, op))
		}
	}
	id := localCheckpointKey("station-wechat-work-v1", a.Revision, owner, g.version, ops)
	p := &wechatFiles{owner: owner, dir: filepath.Join(g.home.Directory, "projects"), pin: localCheckpointKey(id, g.event, g.eventRevision, *build)}
	p.ID, p.Ops = id, ops
	p.evidence = g
	for i := range g.sources {
		g.sources[i].grant.Checkout = g.sources[i].grant.Checkout && p.Allows("server_write")
	}
	p.State = filepath.Join(stationAuthorityDir(s.home.dataDir), "wechat-files", id)
	p.Program = projectbridge.Program{Path: path, Descriptor: build.Manifest, SHA256: build.Binary, Version: build.Version}
	// Keep account reads out of the conversation registry. In particular no
	// change request can use the account root or its resource versions.
	if g.global {
		account := &wechatFiles{owner: owner, dir: g.accountRoot}
		account.ID = localCheckpointKey("station-wechat-account-read-v1", a.Revision, owner, g.version, g.accountRoot, t.projectScope.account[in.Thread])
		account.Ops = []string{"list", "read", "search"}
		account.Program = p.Program
		account.State = filepath.Join(stationAuthorityDir(s.home.dataDir), "wechat-files", account.ID)
		p.pin = localCheckpointKey(p.pin, account.ID)
		p.account = account
	}
	// Workshop access never inherits the account-wide or group root.
	if !in.IsGroup && !in.Surf && !in.Preview && !in.ReportOnly && in.Thread == in.Sender {
		if in.PrivateQuote == "" && in.TaskID == "" && !in.HistoricalReview && !in.BackgroundResult && !in.ConversationDelivery {
			if grant, e := s.readWorkshopApproval(rvcWorkshop, "wechat"); e == nil && p.Allows("server_write") && p.Allows("server_read") && grant.RVC.Allowed(p.dir) {
				if _, e = s.nativeAudioPackage(rvcWorkshop, grant, a.Revision, sent); e == nil {
					p.rvc = grant.RVC
					p.pin = localCheckpointKey(p.pin, grant)
				}
			}
			if grant, e := s.readWorkshopApproval(voiceWorkshop, "wechat"); e == nil && p.Allows("server_write") && grant.Voice.Allowed(p.dir) {
				if _, e = s.nativeAudioPackage(voiceWorkshop, grant, a.Revision, sent); e == nil {
					p.voice = grant.Voice
					p.pin = localCheckpointKey(p.pin, grant)
				}
			}
			if grant, e := s.readWorkshopApproval(mediaWorkshop, "wechat"); e == nil && grant.Media.Allowed(p.dir) {
				if _, e = s.mediaPackage(grant, a.Revision, sent); e == nil {
					p.media = grant.Media
					p.pin = localCheckpointKey(p.pin, grant)
				}
			}
		}
		if grant, e := s.readWorkshopApproval(asrWorkshop, "wechat"); e == nil && grant.Manifest != "" && grant.ASR.Allowed(p.dir) {
			if _, err := s.nativeAudioPackage(asrWorkshop, grant, a.Revision, sent); err == nil {
				p.asr = grant.ASR
				p.pin = localCheckpointKey(p.pin, grant)
			}
		}
		p.bindWorkshop(s, documentWorkshop, a.Revision, sent)
		if p.Allows("server_write") {
			if grant, e := s.readWorkshopApproval(ttsWorkshop, "wechat"); e == nil && grant.Manifest != "" && grant.TTS.Allowed(p.dir) {
				if _, err := s.nativeAudioPackage(ttsWorkshop, grant, a.Revision, sent); err == nil {
					p.tts = grant.TTS
					p.pin = localCheckpointKey(p.pin, grant)
				}
			}
			p.bindWorkshop(s, audioWorkshop, a.Revision, sent)
			p.bindWorkshop(s, documentOutputWorkshop, a.Revision, sent)
		}
	}
	return p, nil
}

func (g *wechatFiles) bindWorkshop(s *localProjectTools, kind workshop, project string, sent time.Time) {
	approval, err := s.readWorkshopApproval(kind, "wechat")
	if err != nil || approval.Project != project || approval.Manifest == "" {
		return
	}
	since, err := time.Parse(time.RFC3339Nano, approval.Since)
	if err != nil || !sent.After(since) {
		return
	}
	scan := scanToolDirectory(s.options.CatalogDirectory)
	p := scan.packages[kind.id]
	if scan.conflicts[kind.id] || !validWorkshop(kind, p) || p.digest != approval.Manifest {
		return
	}
	py, _ := documentbridge.Runtime(p.directory)
	if py == "" || py != approval.Python {
		return
	}
	switch kind {
	case audioWorkshop:
		g.audio, g.audioPython = &p, py
	case documentOutputWorkshop:
		g.output, g.outputPython = &p, py
	case documentWorkshop:
		g.document, g.python = &p, py
	}
	g.pin = localCheckpointKey(g.pin, approval)
}

func (t *stationAttachmentTools) wechatFileStamp(ctx context.Context) string {
	g, e := t.wechatFiles(ctx)
	if e != nil {
		return ""
	}
	return g.pin
}

func (t *stationAttachmentTools) listWechatFiles(ctx context.Context) []mcptools.Tool {
	g, e := t.wechatFiles(ctx)
	if e != nil || t.fileTurn.listed != "" && t.fileTurn.listed != g.pin {
		return nil
	}
	t.fileTurn.listed = g.pin
	rows := g.namedTools(wechatFilePrefix, "仅本微信会话的 projects 子目录。")
	if g.account != nil {
		rows = append(rows, g.account.namedTools(wechatFilePrefix+"account_", "本人私聊专用。只读本账号全部会话的项目文件，按会话目录分隔。跨会话查找请先搜索文件名，按返回的相对路径读取。")...)
	}
	if g.media.Tool.Descriptor != "" {
		tool := mediabridge.Tool(g.media)
		tool.Name = wechatFilePrefix + "media"
		tool.Description = "仅当前微信本人私聊的项目。" + tool.Description
		rows = append(rows, tool)
	}
	if g.rvc.Tool.Descriptor != "" && g.rvc.Confirm(g.rvc.Tool, g.dir, true, false) == nil {
		tool := rvcbridge.Tool(g.rvc)
		tool.Name = wechatFilePrefix + "rvc"
		tool.Description = "仅当前微信本人私聊的项目。" + tool.Description
		rows = append(rows, tool)
	}
	if g.voice.Tool.Descriptor != "" {
		if tool := voicebridge.Tool(g.voice, g.dir); tool.Name != "" {
			tool.Name = wechatFilePrefix + "voice"
			tool.Description = "仅当前微信本人私聊的项目。" + tool.Description
			rows = append(rows, tool)
		}
	}
	if g.tts.Tool.Descriptor != "" {
		tool := asrbridge.SpeechTool()
		tool.Name = wechatFilePrefix + "synthesize"
		tool.Description = "仅当前微信本人私聊的项目。" + tool.Description
		rows = append(rows, tool)
	}
	if g.asr.Tool.Descriptor != "" {
		tool := asrbridge.Tool()
		tool.Name = wechatFilePrefix + "transcribe"
		tool.Description = "仅当前微信本人私聊的项目。" + tool.Description
		rows = append(rows, tool)
	}
	if g.output != nil {
		doc := workspaceDocumentOutputTool(*g.output)
		doc.Name = wechatFilePrefix + "document_output"
		doc.Description = "仅当前微信本人私聊的项目，在本机另存，不发送文件。" + doc.Description
		rows = append(rows, doc)
	}
	if g.audio != nil {
		audio := audiobridge.Tool()
		audio.Name = wechatFilePrefix + "audio"
		audio.Description = "仅当前微信本人私聊的项目，另存到本机，不发送文件。" + audio.Description
		rows = append(rows, audio)
	}
	if g.document != nil {
		doc := workspaceDocumentTool(*g.document)
		doc.Name = wechatFilePrefix + "document"
		doc.Description = "仅当前微信本人私聊的 projects 目录，结果限本私聊使用。" + doc.Description
		rows = append(rows, doc)
	}
	return append(rows, g.sourceTools()...)
}

func (g *wechatFiles) namedTools(prefix, desc string) []mcptools.Tool {
	rows := g.Tools()
	for i := range rows {
		rows[i].Name = prefix + strings.TrimPrefix(rows[i].Name, "server_")
		rows[i].Description = desc + strings.ReplaceAll(rows[i].Description, "server_read", prefix+"read")
	}
	return rows
}

// Lazily bind an immutable conversation root. A changed or removed directory
// under an existing grant must not silently become a new delegation.
func (g *wechatFiles) bind(ctx context.Context, s *localProjectTools, check func(context.Context) error) error {
	unlock, e := hostfile.Lock(s.approvalPath() + ".lock")
	if e != nil {
		return errWechatProject
	}
	defer unlock()
	if check(ctx) != nil {
		return errWechatProject
	}
	access := g.Access("wechat")
	if _, e = os.Lstat(g.State); errors.Is(e, os.ErrNotExist) {
		root, e := workspacefs.EnsurePath(g.dir)
		if e != nil {
			return errWechatProject
		}
		defer root.Close()
		owner := projecttask.Access{Caller: "local-owner", State: g.State}
		if owner.Change("work", g.dir, slices.Clone(g.Ops), false) != nil || access.Change("work", "", slices.Clone(g.Ops), false) != nil {
			return errWechatProject
		}
	} else if e != nil {
		return errWechatProject
	}
	probe := access.Query(ctx, tooltask.Request{Protocol: tooltask.Protocol, Caller: "wechat", TaskID: "check", Tool: projecttask.ID, Action: "query", Operation: "server_status", Parameters: json.RawMessage("{}")})
	page, ok := probe.Result.(agenthost.DirectoryPage)
	if !ok || probe.State != "completed" || probe.Authorization == "" || len(page.Directories) != 1 || page.Directories[0].ID != "work" || !slices.Equal(page.Directories[0].Operations, g.Ops) {
		return errWechatProject
	}
	g.Authorization = probe.Authorization
	return nil
}

func (t *stationAttachmentTools) callWechatFile(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	g, e := t.wechatFiles(ctx)
	action, ok := strings.CutPrefix(name, wechatFilePrefix)
	if e != nil || !ok || g.pin != t.fileTurn.listed {
		return "", errWechatProject
	}
	pin := g.pin
	if action == "sources" || action == "checkout" || strings.HasPrefix(action, "source_") {
		return t.callGrantedSource(ctx, g, action, raw)
	}
	if suffix, account := strings.CutPrefix(action, "account_"); account {
		if g.account == nil {
			return "", errWechatProject
		}
		g, action = g.account, suffix
	}
	op := "server_" + action
	if action == "rvc" {
		if !g.rvc.Allowed(g.dir) || !g.Allows("server_write") || !g.Allows("server_read") {
			return "", errWechatProject
		}
	} else if action == "voice" {
		if !g.voice.Allowed(g.dir) || !g.Allows("server_write") {
			return "", errWechatProject
		}
	} else if action == "synthesize" {
		if g.tts.Tool.Descriptor == "" || !g.Allows("server_write") {
			return "", errWechatProject
		}
	} else if action == "media" {
		if !g.media.Allowed(g.dir) || !g.Allows("server_read") {
			return "", errWechatProject
		}
	} else if action == "transcribe" {
		if g.asr.Tool.Descriptor == "" || !g.Allows("server_read") {
			return "", errWechatProject
		}
	} else if action == "document" {
		if g.document == nil || !g.Allows("server_read") {
			return "", errWechatProject
		}
	} else if action == "document_output" {
		if g.output == nil || !g.Allows("server_read") || !g.Allows("server_write") {
			return "", errWechatProject
		}
	} else if action == "audio" {
		if g.audio == nil || !g.Allows("server_read") || !g.Allows("server_write") {
			return "", errWechatProject
		}
	} else if !g.Allows(op) {
		return "", errWechatProject
	}
	s := t.projects
	release := s.markActive(projecttask.ID)
	defer release()
	tools := s.options.CatalogDirectory
	program, catalog, e := projectbridge.Discover(tools)
	if e != nil || !strings.EqualFold(program.Path, g.Program.Path) || program.Descriptor != g.Program.Descriptor || !strings.EqualFold(program.SHA256, g.Program.SHA256) || program.Version != g.Program.Version {
		return "", errWechatProject
	}
	check := func(c context.Context) error {
		if t.wechatFileStamp(c) != pin {
			return errWechatProject
		}
		return nil
	}
	if e = g.bind(ctx, s, check); e != nil {
		return "", e
	}
	t.fileTurn.used = pin
	if action == "media" {
		releaseMedia := s.markActive(mediaWorkshop.id)
		defer releaseMedia()
		tool, pkg := mediabridge.Discover(tools, catalog)
		if tool != g.media.Tool {
			return "", errWechatProject
		}
		in := portablebridge.Input{Access: g.Access("wechat"), Version: g.Authorization, Root: "work", Validate: check, Watch: check}
		return mediabridge.Invoke(ctx, g.media, pkg, in, raw)
	}
	if action == "transcribe" {
		releaseASR := s.markActive(asrWorkshop.id)
		defer releaseASR()
		tool, pkg := asrbridge.Discover(tools, catalog)
		if tool != g.asr.Tool {
			return "", errWechatProject
		}
		in := portablebridge.Input{Access: g.Access("wechat"), Version: g.Authorization, Root: "work", Validate: check, Watch: check}
		return asrbridge.Invoke(ctx, g.asr, pkg, in, raw)
	}
	if action == "document" {
		releaseDoc := s.markActive(documentPackage)
		defer releaseDoc()
		approved, pkg := documentbridge.Discover(tools, catalog)
		if approved.Descriptor != g.document.digest || approved.Python != g.python || !strings.EqualFold(approved.Directory, g.document.directory) {
			return "", errWechatProject
		}
		return pkg.Invoke(ctx, g.Access("wechat"), g.Authorization, "work", g.python, raw, check, check)
	}
	t.fileTurn.ordinal++
	log := func(req tooltask.Request, receipt *tooltask.Receipt) error {
		_, e := s.wechatProjectHistory(g.owner, g.dir, &req, receipt)
		return e
	}
	ordinal := t.fileTurn.ordinal
	save := func(path string, src io.Reader, size int64, digest string) (string, error) {
		turn := t.trace.TraceID
		if action == "rvc" {
			turn += "/rvc/" + path
		}
		return g.CreateProduct(ctx, "wechat", tools, catalog, turn, ordinal, path, src, size, digest, check, log)
	}
	if action == "rvc" {
		releaseRVC := s.markActive(rvcWorkshop.id)
		defer releaseRVC()
		tool, pkg := rvcbridge.Discover(tools, catalog)
		if tool != g.rvc.Tool {
			return "", errWechatProject
		}
		in := portablebridge.Input{Access: g.Access("wechat"), Version: g.Authorization, Root: "work", Validate: check, Watch: check}
		return rvcbridge.Invoke(ctx, g.rvc, g.dir, pkg, in, raw, save)
	}
	if action == "voice" {
		releaseVoice := s.markActive(voiceWorkshop.id)
		defer releaseVoice()
		tool, pkg := voicebridge.Discover(tools, catalog)
		if tool != g.voice.Tool {
			return "", errWechatProject
		}
		return voicebridge.Synthesize(ctx, g.voice, g.dir, pkg, portablebridge.Input{Validate: check, Watch: check}, raw, save)
	}
	if action == "synthesize" {
		releaseTTS := s.markActive(ttsWorkshop.id)
		defer releaseTTS()
		tool, pkg := asrbridge.Discover(tools, catalog)
		if tool != g.tts.Tool {
			return "", errWechatProject
		}
		return asrbridge.Synthesize(ctx, g.tts, pkg, portablebridge.Input{Validate: check, Watch: check}, raw, save)
	}
	if action == "document_output" {
		releaseDoc := s.markActive(documentPackage)
		defer releaseDoc()
		approved, pkg := documentbridge.Discover(tools, catalog)
		if approved.Descriptor != g.output.digest || approved.Python != g.outputPython || !strings.EqualFold(approved.Directory, g.output.directory) {
			return "", errWechatProject
		}
		in := portablebridge.Input{Access: g.Access("wechat"), Version: g.Authorization, Root: "work", Python: g.outputPython, Validate: check, Watch: check}
		return pkg.Output(ctx, in, raw, save)
	}
	if action == "audio" {
		releaseAudio := s.markActive(audioPackage)
		defer releaseAudio()
		approved, pkg := audiobridge.Discover(tools, catalog)
		if approved.Descriptor != g.audio.digest || approved.Python != g.audioPython || !strings.EqualFold(approved.Directory, g.audio.directory) {
			return "", errWechatProject
		}
		in := portablebridge.Input{Access: g.Access("wechat"), Version: g.Authorization, Root: "work", Python: g.audioPython, Validate: check, Watch: check}
		return audiobridge.Invoke(ctx, pkg, in, raw, save)
	}
	return g.Invoke(ctx, "wechat", tools, catalog, t.trace.TraceID, t.fileTurn.ordinal, op, raw, check, log)
}

type wechatProjectEntry struct {
	Root   string    `json:"root"`
	Time   time.Time `json:"time"`
	Task   string    `json:"task"`
	Op     string    `json:"operation"`
	Path   string    `json:"path"`
	Source string    `json:"source,omitempty"`
	State  string    `json:"state"`
}

// Reserve a write before starting the executable. Keep task identifiers and
// relative paths for the local owner, never incoming messages or file bodies.
func (s *localProjectTools) wechatProjectHistory(owner, dir string, req *tooltask.Request, receipt *tooltask.Receipt) ([]wechatProjectEntry, error) {
	path := filepath.Join(stationAuthorityDir(s.home.dataDir), "wechat-writes-"+localCheckpointKey(owner)+".json")
	if req == nil {
		if _, e := os.Stat(path); errors.Is(e, os.ErrNotExist) {
			return nil, nil
		}
	}
	unlock, e := hostfile.Lock(path + ".lock")
	if e != nil {
		return nil, e
	}
	defer unlock()
	var rows []wechatProjectEntry
	data, e := os.ReadFile(path)
	if !errors.Is(e, os.ErrNotExist) && (e != nil || tooltask.Decode(data, &rows) != nil) {
		return nil, errWechatProject
	}
	if req == nil {
		return rows, nil
	}
	var args struct{ Path, Source string }
	rel, e := filepath.Rel(s.home.root, dir)
	if e != nil || !filepath.IsLocal(rel) || json.Unmarshal(req.Parameters, &args) != nil || !filepath.IsLocal(args.Path) || args.Source != "" && !filepath.IsLocal(args.Source) {
		return nil, errWechatProject
	}
	i := slices.IndexFunc(rows, func(v wechatProjectEntry) bool { return v.Task == req.TaskID })
	if i < 0 {
		if receipt != nil {
			return nil, errWechatProject
		}
		i = len(rows)
		rows = append(rows, wechatProjectEntry{Root: filepath.ToSlash(rel), Time: time.Now().UTC(), Task: req.TaskID, Op: req.Operation, Path: args.Path, Source: args.Source, State: "pending"})
	}
	r := &rows[i]
	if r.Root != filepath.ToSlash(rel) || r.Op != req.Operation || r.Path != args.Path || r.Source != args.Source {
		return nil, errWechatProject
	}
	if receipt != nil && r.State != "completed" {
		r.State = receipt.State
	}
	data, e = json.Marshal(rows)
	if e != nil || hostfile.WritePrivate(path, data) != nil {
		return nil, errWechatProject
	}
	return rows, nil
}
