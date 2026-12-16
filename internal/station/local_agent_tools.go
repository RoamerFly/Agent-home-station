package station

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"wechat-bot/internal/agenthost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginruntime"
	"wechat-bot/internal/stationruntime"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workspacefs"
)

const localAgentToolsRoute = "/api/local/project-tools/agent"

type localAgentToolService struct {
	home    *localHomeService
	root    string
	scratch string
	jobs    *agenthost.Jobs
	mu      sync.Mutex
	cleanup sync.WaitGroup
	closed  bool
}

type localAgentToolInput struct {
	Script   string   `json:"script"`
	Args     []string `json:"args"`
	Currency string   `json:"currency"`
	Key      string   `json:"request_key"`
}

type localAgentToolRun struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Output    string    `json:"output"`
	ExitCode  int       `json:"exit_code"`
	Truncated bool      `json:"truncated"`
	Started   time.Time `json:"started"`
}

func agentToolRunView(run agenthost.Process) localAgentToolRun {
	return localAgentToolRun{run.ID, run.State, run.Output, run.ExitCode, run.Truncated, run.Started}
}

func newLocalAgentToolService(home *localHomeService) *localAgentToolService {
	base := filepath.Join(stationProcessesDir(home.dataDir), "agent-tool-tests")
	s := &localAgentToolService{home: home, root: filepath.Join(home.root, "home", "public_workspace"),
		scratch: filepath.Join(base, "scratch")}
	root, err := workspacefs.EnsurePath(base)
	if err == nil {
		root.Close()
		s.jobs, _ = agenthost.OpenJobs(base)
	}
	return s
}

func (s *localAgentToolService) beginShutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.jobs != nil {
		s.jobs.BeginShutdown()
	}
}

func (s *localAgentToolService) close() {
	s.beginShutdown()
	if s.jobs != nil {
		s.jobs.Close()
	}
	s.cleanup.Wait()
}

func (s *localAgentToolService) scope(id string) string {
	record, err := s.home.identity.Read()
	if err != nil || record.LocalOwner == nil {
		return ""
	}
	return companion.ScopeID("agent-tool-test", record.FishID, record.LocalOwner.ID+"\x00"+id)
}

func (s *localAgentToolService) python() string {
	windows := s.home.windows
	if s.jobs == nil || windows == nil || windows.Validate() != nil {
		return ""
	}
	for _, root := range stationruntime.PackagedCommandRuntimeRoots(windows) {
		if root == filepath.Dir(windows.Pythonw) {
			python := filepath.Join(root, "python.exe")
			if info, err := os.Lstat(python); err == nil && info.Mode().IsRegular() {
				return python
			}
		}
	}
	return ""
}

func (s *localAgentToolService) routes(owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("GET "+localAgentToolsRoute, owner.Protect(s.list))
	mux.HandleFunc("GET "+localAgentToolsRoute+"/{id}", owner.Protect(s.detail))
	mux.HandleFunc("GET "+localAgentToolsRoute+"/{id}/source", owner.Protect(s.source))
	mux.HandleFunc("POST "+localAgentToolsRoute+"/{id}/runs", owner.Protect(s.start))
	mux.HandleFunc("GET "+localAgentToolsRoute+"/{id}/runs/{run}", owner.Protect(s.runStatus))
	mux.HandleFunc("DELETE "+localAgentToolsRoute+"/{id}/runs/{run}", owner.Protect(s.runStatus))
}

func (s *localAgentToolService) list(w http.ResponseWriter, _ *http.Request) {
	tools, skipped, err := s.catalog()
	if err != nil {
		websession.Fail(w, http.StatusServiceUnavailable, "自制工具登记目录暂不可读。")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	websession.Respond(w, http.StatusOK, map[string]any{"tools": tools, "skipped": skipped, "runner_available": s.python() != ""})
}

func (s *localAgentToolService) load(w http.ResponseWriter, id string, detail bool) (localAgentTool, bool) {
	root, err := s.manifestRoot()
	if err == nil {
		defer root.Close()
		var tool localAgentTool
		tool, err = s.readTool(root, id, detail)
		if err == nil {
			return tool, true
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		websession.Fail(w, http.StatusNotFound, "找不到这项已登记的自制工具。")
	} else {
		websession.Fail(w, http.StatusConflict, "自制工具登记或项目目录无法读取。")
	}
	return localAgentTool{}, false
}

func (s *localAgentToolService) detail(w http.ResponseWriter, r *http.Request) {
	tool, ok := s.load(w, r.PathValue("id"), true)
	if !ok {
		return
	}
	var latest *localAgentToolRun
	if scope := s.scope(tool.ID); scope != "" && s.jobs != nil {
		var newest agenthost.Process
		for _, run := range s.jobs.List(scope) {
			if newest.ID == "" || run.Started.After(newest.Started) {
				newest = run
			}
		}
		if newest.ID != "" {
			view := agentToolRunView(newest)
			latest = &view
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	websession.Respond(w, http.StatusOK, map[string]any{"tool": tool, "latest": latest})
}

func (s *localAgentToolService) source(w http.ResponseWriter, r *http.Request) {
	tool, ok := s.load(w, r.PathValue("id"), false)
	if !ok {
		return
	}
	name := r.URL.Query().Get("script")
	if !slices.Contains(tool.Scripts, name) {
		websession.Fail(w, http.StatusNotFound, "找不到该工具的脚本。")
		return
	}
	project, err := workspacefs.OpenPath(filepath.Join(s.root, filepath.FromSlash(tool.Entry)))
	if err == nil {
		defer project.Close()
		var source string
		source, err = readAgentToolText(project, name, 64<<10)
		if err == nil {
			w.Header().Set("Cache-Control", "no-store")
			websession.Respond(w, http.StatusOK, map[string]string{"source": source})
			return
		}
	}
	websession.Fail(w, http.StatusConflict, "脚本无法预览。仅支持 64 KiB 以内的 UTF-8 源文件。")
}

func (s *localAgentToolService) runStatus(w http.ResponseWriter, r *http.Request) {
	scope := s.scope(r.PathValue("id"))
	if scope == "" || s.jobs == nil {
		websession.Fail(w, http.StatusServiceUnavailable, "本机身份或测试记录暂不可用。")
		return
	}
	run, err := s.jobs.Status(scope, r.PathValue("run"), r.Method == http.MethodDelete)
	if err != nil {
		websession.Fail(w, http.StatusNotFound, "找不到这项工具的测试记录。")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	websession.Respond(w, http.StatusOK, agentToolRunView(run))
}

func (in localAgentToolInput) valid(tool localAgentTool) bool {
	if !slices.Contains(tool.Scripts, in.Script) || len(in.Key) < 16 || len(in.Key) > 64 ||
		strings.ContainsAny(in.Key, " \t\r\n\x00") || len(in.Args) > 32 {
		return false
	}
	if in.Script == tool.Script && len(tool.Currency) != 0 {
		return len(in.Args) == 0 && slices.Contains(tool.Currency, in.Currency)
	}
	if in.Currency != "" {
		return false
	}
	total := 0
	for _, arg := range in.Args {
		total += len(arg)
		if len(arg) > 4096 || strings.ContainsRune(arg, 0) {
			return false
		}
	}
	return total <= 8192
}

func (s *localAgentToolService) start(w http.ResponseWriter, r *http.Request) {
	tool, ok := s.load(w, r.PathValue("id"), false)
	if !ok {
		return
	}
	var in localAgentToolInput
	if !websession.Decode(w, r, &in) {
		return
	}
	if !in.valid(tool) {
		websession.Fail(w, http.StatusBadRequest, "测试参数无效，请检查入口、币种或命令行参数。")
		return
	}
	scope, python := s.scope(tool.ID), s.python()
	if scope == "" || python == "" {
		websession.Fail(w, http.StatusServiceUnavailable, "本机身份或 Windows 隔离 Python 未就绪。")
		return
	}
	keyData, _ := json.Marshal(in)
	keySum := sha256.Sum256(keyData)
	key := hex.EncodeToString(keySum[:])
	if run, found := s.jobs.FindByKey(scope, key); found {
		websession.Respond(w, http.StatusAccepted, agentToolRunView(run))
		return
	}
	var snapshot []byte
	if in.Currency != "" {
		var err error
		snapshot, err = agentToolRateSnapshot(r.Context())
		if err != nil {
			websession.Fail(w, http.StatusBadGateway, "未能读取中国银行牌价原文，请稍后重试。")
			return
		}
	}
	run, err := s.launch(r.Context(), tool, in, scope, key, python, snapshot)
	if err != nil {
		websession.Fail(w, http.StatusConflict, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	websession.Respond(w, http.StatusAccepted, agentToolRunView(run))
}

func (s *localAgentToolService) launch(ctx context.Context, tool localAgentTool, in localAgentToolInput, scope, key, python string, snapshot []byte) (agenthost.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return agenthost.Process{}, errors.New("本机服务正在停止或测试请求已取消。")
	}
	if run, found := s.jobs.FindByKey(scope, key); found {
		return run, nil
	}
	for _, run := range s.jobs.List(scope) {
		if run.State == "running" {
			return agenthost.Process{}, errors.New("这个工具已有测试正在运行，请等待或停止后重试。")
		}
	}
	dir, err := workspacefs.EnsurePath(s.scratch)
	if err != nil {
		return agenthost.Process{}, errors.New("测试临时目录不可用。")
	}
	dir.Close()
	scratch, err := os.MkdirTemp(s.scratch, "run-")
	if err != nil {
		return agenthost.Process{}, errors.New("测试临时目录不可用。")
	}
	started := false
	defer func() {
		if !started {
			s.removeScratch(scratch)
		}
	}()
	project := filepath.Join(s.root, filepath.FromSlash(tool.Entry))
	args := in.Args
	if len(snapshot) != 0 {
		name := filepath.Join(scratch, "snapshot.json")
		if err := os.WriteFile(name, snapshot, 0600); err != nil {
			return agenthost.Process{}, errors.New("无法写入测试输入。")
		}
		args = []string{pluginruntime.WindowsProcessPath(name), in.Currency}
	}
	argv := append([]string{python, "-B", "-E", "-s", "-u", "-X", "utf8", pluginruntime.WindowsProcessPath(filepath.Join(project, in.Script))}, args...)
	cfg := agenthost.Config{Mode: "full", Roots: []string{scratch}, OutputBytes: 32 << 10, TimeoutSeconds: 60,
		Windows: s.home.windows, Isolation: &agenthost.Isolation{ReadOnly: []string{filepath.Dir(python), project}}}
	run, err := s.jobs.StartWindowsArgv(cfg, scope, key, scratch, argv, 60, func() bool {
		return s.scope(tool.ID) == scope
	})
	if err != nil {
		return agenthost.Process{}, errors.New("无法启动 Windows 隔离测试，请检查本机运行器。")
	}
	started = true
	s.cleanup.Add(1)
	go s.cleanupRun(scope, run.ID, scratch)
	return run, nil
}

func (s *localAgentToolService) cleanupRun(scope, id, scratch string) {
	defer s.cleanup.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for range ticker.C {
		run, err := s.jobs.Status(scope, id, false)
		if err != nil || run.State != "running" {
			s.removeScratch(scratch)
			return
		}
	}
}

func (s *localAgentToolService) removeScratch(scratch string) {
	name := filepath.Base(scratch)
	if filepath.Dir(scratch) != s.scratch || !strings.HasPrefix(name, "run-") || !agentToolLeaf(name) {
		return
	}
	if root, err := workspacefs.OpenPath(s.scratch); err == nil {
		defer root.Close()
		_ = root.RemoveAll(name)
	}
}

func agentToolRateSnapshot(ctx context.Context) ([]byte, error) {
	body, kind, final, err := mcptools.ReadPublicPluginPage(ctx, localAgentRateSource, 1<<20, 15*time.Second)
	if err != nil {
		return nil, err
	}
	if final != localAgentRateSource || len(body) == 0 || !utf8.Valid(body) {
		return nil, errors.New("invalid rate snapshot")
	}
	hash := sha256.Sum256(body)
	return json.Marshal(map[string]any{"url": final, "content_type": kind, "fetched_at": time.Now().UTC(),
		"bytes": len(body), "body_sha256": hex.EncodeToString(hash[:]), "body": string(body)})
}
