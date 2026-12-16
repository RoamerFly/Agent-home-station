package admin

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
	"wechat-bot/internal/companion"
	"wechat-bot/internal/documentbridge"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/mediabridge"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/publicbridge"
	"wechat-bot/internal/rvcbridge"
	"wechat-bot/internal/tooltask"
	"wechat-bot/internal/voicebridge"
	"wechat-bot/internal/workbench/projectbridge"
	"wechat-bot/internal/workbench/resourcepolicy"
)

type projectSession struct {
	external desktopExternalGrant
	host     *desktopProjects
	grant    desktopGrant
	public   desktopPublicGrant
	comfy    desktopComfyGrant
	trace    companion.Input
	ordinal  int
}

func (p *desktopProjects) session() desktopProjectAccess  { return &projectSession{host: p} }
func (s *projectSession) ForkTools() companion.ToolAccess { return s.host.session() }
func (s *projectSession) SetTrace(in companion.Input) {
	p := s.host
	m := p.m
	*s = projectSession{host: p, trace: in}
	if in.Channel != "wechat" || in.Account == "" || in.Account != m.native.Account() || in.Thread == "" || in.Thread != in.Sender || in.IsGroup || in.Surf || in.TaskID != "" || in.OriginThread != "" || in.Preview || in.HistoricalReview || in.ConversationDelivery || in.RecoveryPrivacy != nil || in.ReportOnly || in.SilentExecution || in.BackgroundResult || in.ReplayNonce != "" || in.TraceID == "" {
		return
	}
	sent, e := time.Parse(time.RFC3339Nano, in.MessageTime)
	if e != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	g, e := p.load()
	files := e == nil && g.ID != "" && g.Thread == in.Thread && sent.After(g.Since)
	grants, _ := p.publicGrants()
	pub := grants[in.Thread]
	online := pub.ID != "" && in.PrivateQuote == "" && sent.After(pub.Since)
	local, _ := p.comfyGrants()
	generation := local[in.Thread]
	canGenerate := generation.ID != "" && in.PrivateQuote == "" && sent.After(generation.Since)
	registered, _ := p.externalGrants()
	ext := registered[in.Thread]
	useExternal := ext.ID != "" && in.PrivateQuote == "" && sent.After(ext.Since)
	if !files && !online && !canGenerate && !useExternal {
		return
	}
	m.mu.Lock()
	lease := m.execution
	m.mu.Unlock()
	if lease == nil || lease.ctx.Err() != nil {
		return
	}
	pol := p.policy(lease.scope)
	if !pol.Running {
		return
	}
	pin := p.binding(pol.Pin)
	if useExternal && slices.Contains(pol.PublicOwners, in.Thread) && pin == ext.Pin && ext.Approved.CheckSession(p.tools) == nil {
		s.external = ext
	}
	if canGenerate && slices.Contains(pol.PublicOwners, in.Thread) && pin == generation.Pin {
		s.comfy = generation
	}
	if online && slices.Contains(pol.PublicOwners, in.Thread) && pin == pub.Pin {
		s.public = pub
	}
	if files && slices.Contains(pol.Owners, g.Thread) && pin == g.Pin {
		s.grant = g
	}
}
func (s *projectSession) MemoryResultAuthorization() string {
	if s.external.ID != "" {
		return agentID("desktop-external", s.external.ID, s.comfy.ID, s.public.ID, s.grant.ID)
	}
	if s.comfy.ID != "" {
		return agentID("desktop-comfy", s.comfy.ID, s.public.ID, s.grant.ID)
	}
	if s.public.ID != "" {
		return agentID("desktop-public", s.public.ID, s.grant.ID)
	}
	return s.grant.ID
}
func (s *projectSession) MemoryResultAuthorized(stamp string) bool {
	return stamp != "" && stamp == s.MemoryResultAuthorization() && s.ValidateGenerationSources(context.Background()) == nil
}
func (s *projectSession) ValidateGenerationSources(ctx context.Context) error {
	if s.grant.ID == "" && s.public.ID == "" && s.comfy.ID == "" && s.external.ID == "" {
		return nil
	}
	p := s.host
	m := p.m
	m.mu.Lock()
	lease := m.execution
	m.mu.Unlock()
	if ctx.Err() != nil || lease == nil || lease.ctx.Err() != nil || m.native.Account() != s.trace.Account {
		return errDesktopProject
	}
	pol := p.policy(lease.scope)
	pin := p.binding(pol.Pin)
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.external.ID != "" {
		grants, e := p.externalGrants()
		if e != nil || !pol.Running || !slices.Contains(pol.PublicOwners, s.trace.Thread) || pin != s.external.Pin || grants[s.trace.Thread].ID != s.external.ID || s.external.Approved.CheckSession(p.tools) != nil {
			return errDesktopProject
		}
	}
	if s.comfy.ID != "" {
		grants, e := p.comfyGrants()
		if e != nil || !pol.Running || !slices.Contains(pol.PublicOwners, s.trace.Thread) || pin != s.comfy.Pin || grants[s.trace.Thread].ID != s.comfy.ID {
			return errDesktopComfy
		}
	}
	if s.public.ID != "" {
		grants, e := p.publicGrants()
		if e != nil || !pol.Running || !slices.Contains(pol.PublicOwners, s.trace.Thread) || pin != s.public.Pin || grants[s.trace.Thread] != s.public {
			return publicbridge.ErrAccess
		}
	}
	if s.grant.ID == "" {
		return nil
	}
	if !pol.Running || !slices.Contains(pol.Owners, s.trace.Thread) || pin != s.grant.Pin {
		return errDesktopProject
	}
	g, e := p.load()
	if e != nil || g.ID != s.grant.ID || g.Directory != s.grant.Directory || g.Program != s.grant.Program || g.Thread != s.grant.Thread || g.State != s.grant.State || !slices.Equal(g.Ops, s.grant.Ops) || !p.separateResources(g.Directory) || g.Authorization != s.grant.Authorization || g.Pin != s.grant.Pin || g.DocumentOutput != s.grant.DocumentOutput || g.RVC != s.grant.RVC || g.Voice != s.grant.Voice || g.Media != s.grant.Media || g.TTS != s.grant.TTS || g.ASR != s.grant.ASR || g.Audio != s.grant.Audio || g.Document != s.grant.Document {
		return errDesktopProject
	}
	return nil
}
func (s *projectSession) checkIdentity(ctx context.Context) error {
	if s.grant.ID == "" {
		return errDesktopProject
	}
	return s.checkLogin(ctx)
}
func (s *projectSession) checkLogin(ctx context.Context) error {
	if err := s.ValidateGenerationSources(ctx); err != nil {
		return err
	}
	p := s.host
	m := p.m
	if e := m.checkWechatSubmission(ctx); e != nil {
		return e
	}
	m.mu.Lock()
	if m.config.AI == nil {
		m.mu.Unlock()
		return errStationChanged
	}
	ai := *m.config.AI
	m.mu.Unlock()
	if ai.Source == "station" && m.bridge.verify(ctx, m.dir, ai) != nil {
		return errStationChanged
	}
	return s.ValidateGenerationSources(ctx)
}
func (s *projectSession) check(ctx context.Context) error {
	if err := s.checkIdentity(ctx); err != nil {
		return err
	}
	prog, catalog, e := projectbridge.Discover(s.host.tools)
	if e != nil || prog != s.grant.Program || !projectbridge.SeparatePackages(s.grant.Directory, catalog) {
		return errDesktopProject
	}
	return s.ValidateGenerationSources(ctx)
}

const projectPrefix = "desktop_project_"

func (g desktopGrant) resources() resourcepolicy.Grant {
	return resourcepolicy.Grant{Rights: g.Rights, Directory: g.Directory, RVC: g.RVC, Voice: g.Voice, Media: g.Media, TTS: g.TTS, ASR: g.ASR, Document: g.Document, DocumentOutput: g.DocumentOutput, Audio: g.Audio}
}
func (s *projectSession) rvcAllowed() bool {
	return s.trace.PrivateQuote == "" && s.grant.resources().Allows(rvcbridge.Name)
}
func (s *projectSession) voiceAllowed() bool {
	return s.trace.PrivateQuote == "" && s.grant.resources().Allows(voicebridge.Name)
}
func (g desktopGrant) speechAllowed() bool {
	return g.resources().Allows(asrbridge.SpeechName)
}
func (g desktopGrant) audioAllowed() bool {
	return g.resources().Allows(audiobridge.Name)
}

func (g desktopGrant) outputAllowed() bool {
	return g.resources().Allows(documentbridge.OutputName)
}

func (s *projectSession) prepareProduct(ctx context.Context, name string, args json.RawMessage) (string, error) {
	expected, allowed, discover := s.grant.Audio, s.grant.audioAllowed(), audiobridge.Discover
	if name == privateRVCTool {
		expected, allowed, discover = s.grant.RVC.Tool, s.rvcAllowed(), rvcbridge.Discover
	}
	if name == privateVoiceTool {
		expected, allowed, discover = s.grant.Voice.Tool, s.voiceAllowed(), voicebridge.Discover
	}
	if name == privateTTSTool {
		expected, allowed, discover = s.grant.TTS.Tool, s.grant.speechAllowed(), asrbridge.Discover
	}
	if name == privateDocumentOutputTool {
		expected, allowed = s.grant.DocumentOutput, s.grant.outputAllowed()
		discover = func(dir string, catalog pluginhost.ToolCatalog) (portablebridge.Approval, portablebridge.Package) {
			doc, pkg := documentbridge.Discover(dir, catalog)
			return doc, portablebridge.Package(pkg)
		}
	}
	if !allowed || s.checkIdentity(ctx) != nil {
		return "", errDesktopProject
	}
	p := s.host
	program, catalog, e := projectbridge.Discover(p.tools)
	if e != nil || program != s.grant.Program || !projectbridge.SeparatePackages(s.grant.Directory, catalog) {
		return "", errDesktopProject
	}
	approval, pkg := discover(p.tools, catalog)
	if approval != expected {
		return "", portablebridge.ErrAccess
	}
	validate := func(c context.Context) error {
		if e := s.checkIdentity(c); e != nil {
			return e
		}
		prog, current, e := projectbridge.Discover(p.tools)
		if e != nil || prog != s.grant.Program || !projectbridge.SeparatePackages(s.grant.Directory, current) {
			return errDesktopProject
		}
		live, _ := discover(p.tools, current)
		if live != approval {
			return portablebridge.ErrAccess
		}
		return s.ValidateGenerationSources(c)
	}
	s.ordinal++
	ordinal := s.ordinal
	in := portablebridge.Input{Access: s.grant.Access("wechat"), Version: s.grant.Authorization, Root: "work", Python: approval.Python, Validate: validate, Watch: s.ValidateGenerationSources}
	save := func(path string, src io.Reader, size int64, digest string) (string, error) {
		turn := s.trace.TraceID
		if name == privateRVCTool {
			turn += "/rvc/" + path
		}
		return s.grant.CreateProduct(ctx, "wechat", p.tools, catalog, turn, ordinal, path, src, size, digest, validate, s.log)
	}
	if name == privateRVCTool {
		return rvcbridge.Invoke(ctx, s.grant.RVC, s.grant.Directory, pkg, in, args, save)
	}
	if name == privateVoiceTool {
		return voicebridge.Synthesize(ctx, s.grant.Voice, s.grant.Directory, pkg, in, args, save)
	}
	if name == privateTTSTool {
		return asrbridge.Synthesize(ctx, s.grant.TTS, pkg, in, args, save)
	}
	if name == privateDocumentOutputTool {
		return documentbridge.Package(pkg).Output(ctx, in, args, save)
	}
	return audiobridge.Invoke(ctx, pkg, in, args, save)
}

func (s *projectSession) mediaPackage() (portablebridge.Package, error) {
	g := s.grant
	if s.trace.PrivateQuote != "" || !g.resources().Allows(mediabridge.Name) {
		return portablebridge.Package{}, mediabridge.ErrAccess
	}
	program, catalog, e := projectbridge.Discover(s.host.tools)
	if e != nil || program != g.Program || !projectbridge.SeparatePackages(s.grant.Directory, catalog) {
		return portablebridge.Package{}, errDesktopProject
	}
	a, pkg := mediabridge.Discover(s.host.tools, catalog)
	if a != g.Media.Tool {
		return portablebridge.Package{}, mediabridge.ErrAccess
	}
	return pkg, nil
}
func (s *projectSession) analyzeMedia(ctx context.Context, args json.RawMessage) (string, error) {
	pkg, e := s.mediaPackage()
	if e != nil {
		return "", e
	}
	validate := func(c context.Context) error {
		if err := s.checkIdentity(c); err != nil {
			return err
		}
		_, err := s.mediaPackage()
		return err
	}
	in := portablebridge.Input{Access: s.grant.Access("wechat"), Version: s.grant.Authorization, Root: "work", Validate: validate, Watch: s.ValidateGenerationSources}
	return mediabridge.Invoke(ctx, s.grant.Media, pkg, in, args)
}

func (s *projectSession) asrPackage() (portablebridge.Package, error) {
	g := s.grant
	if !g.resources().Allows(asrbridge.Name) {
		return portablebridge.Package{}, errDesktopProject
	}
	program, catalog, e := projectbridge.Discover(s.host.tools)
	if e != nil || program != g.Program || !projectbridge.SeparatePackages(s.grant.Directory, catalog) {
		return portablebridge.Package{}, errDesktopProject
	}
	approval, pkg := asrbridge.Discover(s.host.tools, catalog)
	if approval != g.ASR.Tool {
		return portablebridge.Package{}, asrbridge.ErrAccess
	}
	return pkg, nil
}
func (s *projectSession) transcribe(ctx context.Context, args json.RawMessage) (string, error) {
	pkg, e := s.asrPackage()
	if e != nil {
		return "", e
	}
	validate := func(c context.Context) error {
		if err := s.checkIdentity(c); err != nil {
			return err
		}
		_, err := s.asrPackage()
		return err
	}
	in := portablebridge.Input{Access: s.grant.Access("wechat"), Version: s.grant.Authorization, Root: "work", Validate: validate, Watch: s.ValidateGenerationSources}
	return asrbridge.Invoke(ctx, s.grant.ASR, pkg, in, args)
}

func (g desktopGrant) documentAllowed() bool {
	return g.resources().Allows(documentbridge.Name)
}

// A missing optional tool must not disable the rest of the project grant.
// Never substitute another document processor or forward the original file.
func (s *projectSession) documentPackage() (documentbridge.Package, error) {
	if !s.grant.documentAllowed() {
		return documentbridge.Package{}, errDesktopProject
	}
	p := s.host
	program, catalog, err := projectbridge.Discover(p.tools)
	if err != nil || program != s.grant.Program || !projectbridge.SeparatePackages(s.grant.Directory, catalog) {
		return documentbridge.Package{}, errDesktopProject
	}
	doc, pkg := documentbridge.Discover(p.tools, catalog)
	if doc != s.grant.Document {
		return documentbridge.Package{}, documentbridge.ErrAccess
	}
	return pkg, nil
}

func (s *projectSession) readDocument(ctx context.Context, args json.RawMessage) (string, error) {
	if !s.grant.documentAllowed() || s.checkIdentity(ctx) != nil {
		return "", errDesktopProject
	}
	pkg, err := s.documentPackage()
	if err != nil {
		return "", err
	}
	validate := func(ctx context.Context) error {
		if err := s.checkIdentity(ctx); err != nil {
			return err
		}
		_, err := s.documentPackage()
		return err
	}
	return pkg.Invoke(ctx, s.grant.Access("wechat"), s.grant.Authorization, "work", s.grant.Document.Python, args, validate, s.ValidateGenerationSources)
}

func (s *projectSession) List(ctx context.Context) ([]mcptools.Tool, error) {
	if err := s.ValidateGenerationSources(ctx); err != nil {
		return nil, err
	}
	if s.grant.ID == "" {
		return s.extraTools(), nil
	}
	prog, catalog, err := projectbridge.Discover(s.host.tools)
	if err != nil || !projectbridge.SeparatePackages(s.grant.Directory, catalog) || projectbridge.Review(ctx, s.grant.Access("wechat"), s.grant.Authorization, s.grant.Program, prog, catalog) != "" {
		return s.extraTools(), nil
	}
	tools := s.grant.Tools()
	for i := range tools {
		tools[i].Name = projectPrefix + strings.TrimPrefix(tools[i].Name, "server_")
		tools[i].Description = "本机主人指定的私聊项目。" + strings.ReplaceAll(tools[i].Description, "server_", projectPrefix)
	}
	if s.rvcAllowed() || s.voiceAllowed() || s.grant.speechAllowed() || s.grant.audioAllowed() || s.grant.outputAllowed() {
		if s.rvcAllowed() {
			if a, _ := rvcbridge.Discover(s.host.tools, catalog); s.grant.RVC.Confirm(a, s.grant.Directory, true, false) == nil {
				tool := rvcbridge.Tool(s.grant.RVC)
				tool.Name = privateRVCTool
				tool.Description = "只限当前可信私聊的授权项目。" + tool.Description
				tools = append(tools, tool)
			}
		}
		if s.voiceAllowed() {
			if a, _ := voicebridge.Discover(s.host.tools, catalog); a == s.grant.Voice.Tool {
				if tool := voicebridge.Tool(s.grant.Voice, s.grant.Directory); tool.Name != "" {
					tool.Name = privateVoiceTool
					tool.Description = "只限当前可信私聊的授权项目。" + tool.Description
					tools = append(tools, tool)
				}
			}
		}
		if s.grant.speechAllowed() {
			if a, _ := asrbridge.Discover(s.host.tools, catalog); a == s.grant.TTS.Tool {
				tool := asrbridge.SpeechTool()
				tool.Name = privateTTSTool
				tool.Description = "仅当前可信私聊的授权项目，保存后不会发送文件。" + tool.Description
				tools = append(tools, tool)
			}
		}
		if s.grant.outputAllowed() {
			if doc, _ := documentbridge.Discover(s.host.tools, catalog); doc == s.grant.DocumentOutput {
				tool := documentbridge.OutputTool(doc.PDF, doc.OCR)
				tool.Name = privateDocumentOutputTool
				tool.Description = "仅限当前可信私聊授权项目，在本机另存文档，不发送文件。" + tool.Description
				tools = append(tools, tool)
			}
		}
		if a, _ := audiobridge.Discover(s.host.tools, catalog); s.grant.audioAllowed() && a == s.grant.Audio {
			tool := audiobridge.Tool()
			tool.Name = privateAudioTool
			tool.Description = "仅限当前可信私聊授权项目，保存至本机，不发送文件。" + tool.Description
			tools = append(tools, tool)
		}
	}
	if _, err := s.mediaPackage(); err == nil && s.grant.Media.Confirm(s.grant.Media.Tool, s.grant.Directory, true) == nil {
		tool := mediabridge.Tool(s.grant.Media)
		tool.Name = privateMediaTool
		tool.Description = "仅限本次可信私聊明确要求提交给模型服务的项目素材。" + tool.Description
		tools = append(tools, tool)
	}
	if _, err := s.asrPackage(); err == nil {
		tool := asrbridge.Tool()
		tool.Name = privateASRTool
		tool.Description = "仅限当前可信私聊的授权项目。" + tool.Description
		tools = append(tools, tool)
	}
	if _, err := s.documentPackage(); err == nil {
		doc := documentbridge.Tool(s.grant.Document.PDF, s.grant.Document.OCR)
		doc.Name = privateDocumentTool
		doc.Description = "仅限当前可信私聊的授权项目，提取结果仅用于回复本私聊。" + doc.Description
		tools = append(tools, doc)
	}
	return append(tools, s.extraTools()...), nil
}
func (s *projectSession) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if name == privateMediaTool {
		return s.analyzeMedia(ctx, args)
	}
	if name == privateASRTool {
		return s.transcribe(ctx, args)
	}
	if name == privateExternalTool {
		return s.callExternal(ctx, args)
	}
	if name == privateComfyTool {
		return s.callComfy(ctx, args)
	}
	if desktopReader(name) {
		return s.callPublic(ctx, name, args)
	}
	if name == privateRVCTool || name == privateVoiceTool || name == privateTTSTool || name == privateAudioTool || name == privateDocumentOutputTool {
		return s.prepareProduct(ctx, name, args)
	}
	if name == privateDocumentTool {
		return s.readDocument(ctx, args)
	}
	op := "server_" + strings.TrimPrefix(name, projectPrefix)
	if !strings.HasPrefix(name, projectPrefix) || !s.grant.Allows(op) {
		return "", errDesktopProject
	}
	p := s.host
	prog, catalog, err := projectbridge.Discover(p.tools)
	if err != nil || prog != s.grant.Program || !projectbridge.SeparatePackages(s.grant.Directory, catalog) {
		return "", errDesktopProject
	}
	if op == "server_staged_tasks" {
		tools, err := s.List(ctx)
		if err != nil {
			return "", err
		}
		p.mu.Lock()
		rows, err := p.records()
		p.mu.Unlock()
		if err != nil {
			return "", err
		}
		var records []projectbridge.StageRecord
		for _, r := range rows {
			if r.Grant == s.grant.ID && r.Thread == s.trace.Thread && !r.Cleared {
				records = append(records, projectbridge.StageRecord{Stage: r.Stage, Task: r.Task, Operation: r.Operation, Path: r.Path, State: r.State, Progress: r.Progress, Probe: r.Probe})
			}
		}
		return s.grant.Tasks(ctx, "wechat", args, records, tools, s.check)
	}
	s.ordinal++
	return s.grant.Invoke(ctx, "wechat", p.tools, catalog, s.trace.TraceID, s.ordinal, op, args, s.check, s.log)
}

type projectEvent struct {
	Cleared   bool                           `json:"cleared,omitempty"`
	Stage     string                         `json:"stage,omitempty"`
	Grant     string                         `json:"grant,omitempty"`
	Probe     bool                           `json:"probe,omitempty"`
	Progress  *tooltask.Progress             `json:"progress,omitempty"`
	Time      time.Time                      `json:"time"`
	Thread    string                         `json:"thread"`
	Task      string                         `json:"task"`
	Operation string                         `json:"operation"`
	Directory *projectbridge.DirectoryRecord `json:"directory,omitempty"`
	Path      string                         `json:"path"`
	Source    string                         `json:"source,omitempty"`
	State     string                         `json:"state"`
	Error     string                         `json:"error,omitempty"`
}

func (p *desktopProjects) history() string {
	return filepath.Join(p.m.dir, "desktop-project-history.bin")
}
func (p *desktopProjects) records() ([]projectEvent, error) {
	rows := []projectEvent{}
	data, e := os.ReadFile(p.history())
	if errors.Is(e, os.ErrNotExist) {
		return rows, nil
	}
	if e == nil {
		data, e = p.m.bridge.protect(p.history(), data, false)
	}
	if e != nil || json.Unmarshal(data, &rows) != nil {
		return nil, errors.New("项目操作记录不可读")
	}
	return rows, nil
}
func (s *projectSession) log(req tooltask.Request, receipt *tooltask.Receipt) error {
	p := s.host
	p.mu.Lock()
	defer p.mu.Unlock()
	rows, e := p.records()
	if e != nil {
		return e
	}
	var args struct {
		Path, Source string
		Directory    *projectbridge.DirectoryRecord
	}
	if json.Unmarshal(req.Parameters, &args) != nil {
		return errDesktopProject
	}
	i := slices.IndexFunc(rows, func(r projectEvent) bool { return r.Task == req.TaskID })
	if i < 0 {
		i = len(rows)
		rows = append(rows, projectEvent{Grant: s.grant.ID, Time: time.Now().UTC(), Thread: s.trace.Thread, Task: req.TaskID, Operation: req.Operation, Stage: projectbridge.StagingID(req), Probe: projectbridge.ProgressProbe(req), Directory: args.Directory, Path: args.Path, Source: args.Source, State: "pending"})
	}
	r := &rows[i]
	if r.Path != args.Path || r.Operation != req.Operation || r.Source != args.Source || r.Thread != s.trace.Thread {
		return errors.New("本轮已有其他文件操作，请核对记录并重新发起")
	}
	if receipt != nil && r.State != "completed" {
		if receipt.Progress.Unit != "" {
			r.Progress = &receipt.Progress
		}
		r.State = receipt.State
		r.Error = receipt.ErrorCode
	}
	return p.saveProjectRecords(rows)
}
func (p *desktopProjects) saveProjectRecords(rows []projectEvent) error {
	data, e := json.Marshal(rows)
	if e == nil {
		data, e = p.m.bridge.protect(p.history(), data, true)
	}
	if e != nil {
		return e
	}
	return writePrivate(p.history(), data)
}
