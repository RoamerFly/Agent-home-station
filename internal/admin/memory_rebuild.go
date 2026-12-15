package admin

import (
	"context"
	"errors"
	"net/http"
	"time"
	"wechat-bot/internal/companion"
)

// Explicit rebuilds run independently of WeChat readiness and never send. They
// are persisted before launch and included in drain/close lifecycle accounting.
func (m *Manager) startMemoryRebuild(id string) error {
	return m.rebuildForSource(id, roleMemoryView{store: m.memory, token: m.desktopRoundScope()})
}

func (m *Manager) rebuildForSource(id string, source roleMemoryView, resume ...string) error {
	m.mu.Lock()
	c := cloneConfig(m.config)
	token := m.desktopRoundScopeLocked()
	dir := m.stateDirFor(c, m.executionEpoch)
	m.mu.Unlock()
	if token != source.token || c.linked() != source.linked {
		return errStationChanged
	}
	key := source.publicID(id)
	m.memoryRunnerMu.Lock()
	defer m.memoryRunnerMu.Unlock()
	if m.memoryRunnersClosed || m.draining() {
		return errors.New("正在停止或等待更新，请稍后再试")
	}
	if m.memoryRunners == nil {
		m.memoryRunners = map[string]context.CancelFunc{}
	}
	if _, ok := m.memoryRunners[key]; ok {
		return companion.ErrCompressionInProgress
	}
	if !m.Config().Companion.Permissions.Remember {
		return errors.New("记忆权限未开启")
	}
	ctx, cancel := context.WithCancel(context.Background())
	current := m.memorySourceGuard(ctx, c, token)
	store := m.memory
	release := func() {}
	if source.linked {
		var err error
		store, release, err = m.acquireStationMemory(dir)
		if err != nil {
			cancel()
			return err
		}
	}
	if !current() || store != source.store {
		cancel()
		release()
		return errStationChanged
	}
	m.memoryRunners[key] = cancel
	m.memoryRunnerWG.Add(1)
	var e error
	if len(resume) > 0 {
		e = store.SetRebuildPaused(ctx, id, resume[0], false)
	} else if progress, err := store.RebuildProgress(ctx, id); err != nil {
		e = err
	} else if progress.Paused {
		e = errors.New("任务已暂停，请刷新后继续")
	} else {
		e = store.QueueRebuild(ctx, id)
	}
	if e != nil {
		release()
		cancel()
		delete(m.memoryRunners, key)
		m.memoryRunnerWG.Done()
		return e
	}
	go func() {
		defer m.memoryRunnerWG.Done()
		defer func() { cancel(); m.memoryRunnerMu.Lock(); delete(m.memoryRunners, key); m.memoryRunnerMu.Unlock() }()
		defer release()
		if !current() {
			store.MemoryError(ctx, id, errStationChanged)
			return
		}
		var engine *companion.Engine
		var embedding companion.EmbeddingConfig
		var err error
		if source.linked {
			// No independent maintenance credentials, provider override or embedding
			// endpoint may receive connected conversation history.
			model := stationSummaryModel{m: m, ai: *c.AI, current: current}
			engine, err = companion.New(c.sharedCompanion(), store, model, c.SystemPrompt)
		} else {
			makeModel := m.makeModel
			if m.bridge != nil {
				makeModel = m.inMemoryModel
			}
			provider, e := makeModel(c)
			if e != nil {
				store.MemoryError(ctx, id, e)
				return
			}
			defer provider.CloseIdleConnections()
			engine, err = companion.New(c.sharedCompanion(), store, provider, c.SystemPrompt)
			if err == nil {
				cfg, e := m.loadMemoryServices()
				if e != nil {
					store.MemoryError(ctx, id, e)
					return
				}
				embedding = cfg.Embedding
				engine.Config.Memory = &cfg.Settings
				if cfg.Maintenance.Model != "" {
					engine.MemoryModel, err = m.memoryProvider(cfg)
				}
			}
		}
		if err != nil {
			store.MemoryError(ctx, id, err)
			return
		}
		engine.MemoryAllowed = current
		for ctx.Err() == nil {
			if !current() {
				store.MemoryError(ctx, id, errors.New("memory permission revoked"))
				return
			}
			complete, err := store.IndexArchives(ctx, id, 20)
			if err == nil {
				err = engine.MaintainScope(ctx, id, true)
			}
			if errors.Is(err, companion.ErrCompressionInProgress) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
					continue
				}
			}
			if err != nil {
				store.MemoryError(ctx, id, err)
				return
			}
			if !current() {
				store.MemoryError(ctx, id, errStationChanged)
				return
			}
			n := 0
			if !source.linked {
				n, err = store.RebuildEmbeddings(ctx, id, embedding, 32)
			}
			if err != nil {
				store.MemoryError(ctx, id, err)
				return
			}
			pending, err := store.MaintenancePending(ctx, id)
			if err != nil {
				store.MemoryError(ctx, id, err)
				return
			}
			if complete && !pending && n < 32 {
				m.memoryRunnerMu.Lock()
				if ctx.Err() == nil {
					err = store.CompleteRebuild(ctx, id)
				}
				m.memoryRunnerMu.Unlock()
				if err != nil {
					store.MemoryError(ctx, id, err)
				}
				return
			}
		}
	}()
	return nil
}
func (m *Manager) memoryRebuildBusy() bool {
	m.memoryRunnerMu.Lock()
	defer m.memoryRunnerMu.Unlock()
	return len(m.memoryRunners) > 0
}
func (m *Manager) closeMemoryRunners() {
	m.memoryRunnerMu.Lock()
	m.memoryRunnersClosed = true
	for _, cancel := range m.memoryRunners {
		cancel()
	}
	m.memoryRunnerMu.Unlock()
	m.memoryRunnerWG.Wait()
}

func (s *Server) memoryRebuildRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/memory/{scope}/rebuild", s.memoryRoute(func(w http.ResponseWriter, r *http.Request) {
		s.rebuildControl(w, r, false)
	}))
	mux.HandleFunc("POST /api/memory/{scope}/rebuild/control", s.memoryRoute(func(w http.ResponseWriter, r *http.Request) {
		s.rebuildControl(w, r, true)
	}))
	mux.HandleFunc("POST /api/memory/{scope}/rebuild", s.memoryRoute(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("scope")
		if _, e := s.manager.roleScope(r.Context(), id); e != nil {
			fail(w, 404, "会话不存在")
			return
		}
		if e := s.manager.rebuildForSource(id, s.manager.roleMemory(r.Context())); e != nil {
			fail(w, 409, e.Error())
			return
		}
		respond(w, 202, map[string]any{"queued": true, "scope": s.manager.roleMemory(r.Context()).publicID(id), "linked": s.manager.roleMemory(r.Context()).linked, "status_url": "/api/memory/" + s.manager.roleMemory(r.Context()).publicID(id), "automatic_budget_applies": false})
	}))
}

func (s *Server) rebuildControl(w http.ResponseWriter, r *http.Request, change bool) {
	m, ctx, id := s.manager, r.Context(), r.PathValue("scope")
	if _, err := m.roleScope(ctx, id); err != nil {
		fail(w, 404, "会话不存在")
		return
	}
	view := m.roleMemory(ctx)
	var q struct{ Action, Request string }
	if change {
		if !decode(w, r, &q) {
			return
		}
		if q.Request == "" || (q.Action != "pause" && q.Action != "resume") {
			fail(w, 400, "请选择当前重建任务")
			return
		}
		if q.Action == "resume" {
			if err := m.rebuildForSource(id, view, q.Request); err != nil {
				fail(w, 409, "无法继续，请核对当前任务与记忆权限")
				return
			}
		}
	}
	m.memoryRunnerMu.Lock()
	defer m.memoryRunnerMu.Unlock()
	if view.token != m.desktopRoundScope() {
		fail(w, 409, "记忆来源已变化")
		return
	}
	cancel := m.memoryRunners[view.publicID(id)]
	if q.Action == "pause" {
		if err := view.store.SetRebuildPaused(ctx, id, q.Request, true); err != nil {
			fail(w, 409, "重建任务已变化，请刷新")
			return
		}
		if cancel != nil {
			cancel()
		}
	}
	v, err := view.store.RebuildProgress(ctx, id)
	if err != nil {
		fail(w, 503, "无法读取重建进度")
		return
	}
	v.Running = cancel != nil
	respond(w, 200, v)
}
