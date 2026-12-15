package station

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/creatorcoord"
	"wechat-bot/internal/workbench/creatorledger"
)

type creatorAutomation struct {
	chat            *localChatService
	bilibili        creatorAutomationLane
	douyin          creatorAutomationLane
	biliCleanupJobs biliCleanupJobs
	biliReviewJobs  biliReviewJobs
	biliDanmaku     biliDanmakuWorker
}

type creatorAutomationLane struct {
	ownerWarning    atomic.Value
	wake            chan struct{}
	gateOnce        sync.Once
	gate            chan struct{}
	nextWrite       time.Time
	nextCatalog     time.Time
	nextCommentScan time.Time
}

// A waiting manual request can take the slot before the next background tick.
func (l *creatorAutomationLane) operationGate() chan struct{} {
	l.gateOnce.Do(func() { l.gate = make(chan struct{}, 1) })
	return l.gate
}

func (c *creatorAutomation) lane(app string) *creatorAutomationLane {
	if app == "douyin" {
		return &c.douyin
	}
	return &c.bilibili
}

type creatorPlatformAccount struct {
	App, Fish, Owner, ID, Scope string
	Cookie                      string
	Nav                         map[string]any
	Douyin                      localDouyinWebRecord
	Profile                     string
}

func (c *creatorAutomation) account(ctx context.Context, app string) (creatorPlatformAccount, error) {
	owner, err := c.chat.home.applicationOwner()
	if err != nil {
		return creatorPlatformAccount{}, err
	}
	a := creatorPlatformAccount{App: app, Owner: owner.ID, Fish: owner.FishID}
	switch app {
	case "bilibili":
		b := c.chat.home.biliWorkbench
		if b == nil {
			return a, errors.New("B 站工作台尚未就绪")
		}
		b.mu.Lock()
		a.Cookie = b.cookie()
		b.mu.Unlock()
		a.Nav, err = b.creatorAccount(ctx, a.Cookie)
		a.ID = biliString(a.Nav["mid"])
	case "douyin":
		m := c.chat.home.douyinWeb
		if m == nil {
			return a, errors.New("抖音工作台尚未就绪")
		}
		a.Douyin, a.Profile, err = m.noticeState(a.Fish)
		a.ID = a.Douyin.NoticeAccount
		if err == nil && (a.ID == "" || !a.Douyin.NoticeAgent) {
			err = errors.New("请先在抖音工作台开启互动通知读取")
		}
	default:
		err = errors.New("创作者工作台应用无效")
	}
	if err != nil {
		return a, err
	}
	a.Scope = localCheckpointKey("creator-automation-v1", a.Fish, a.Owner, a.App, a.ID)
	return a, nil
}

func (c *creatorAutomation) localBiliRoundAccount(ctx context.Context) (creatorPlatformAccount, error) {
	b := c.chat.home.biliWorkbench
	if b != nil {
		session := b.savedSession()
		id := savedBiliMID(session)
		if id != "" {
			owner, err := c.chat.home.applicationOwner()
			if err != nil {
				return creatorPlatformAccount{}, err
			}
			return creatorPlatformAccount{App: "bilibili", Fish: owner.FishID, Owner: owner.ID, ID: id, Cookie: session.Cookie,
				Scope: localCheckpointKey("creator-automation-v1", owner.FishID, owner.ID, "bilibili", id)}, nil
		}
	}
	return c.account(ctx, "bilibili")
}

func (c *creatorAutomation) routes(owner *websession.Store, mux *http.ServeMux, app string) {
	handle := owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
		defer cancel()
		stop := context.AfterFunc(c.chat.ctx, cancel)
		defer stop()
		var a creatorPlatformAccount
		var err error
		if app == "bilibili" {
			a, err = c.localBiliRoundAccount(ctx)
		} else {
			a, err = c.account(ctx, app)
		}
		if err != nil {
			websession.Fail(w, 409, err.Error())
			return
		}
		if r.Method == http.MethodGet && app == "bilibili" && r.URL.Query().Get("view") == "review-progress" {
			work := r.URL.Query().Get("work_id")
			if !validCreatorWorkID(app, work) {
				websession.Fail(w, 400, "请选择要审核回复的作品")
				return
			}
			websession.Respond(w, 200, map[string]any{"job": c.biliReviewJobs.view(a.Scope, work)})
			return
		}
		db, err := openCreatorLedger(ctx, c.chat.home.dataDir)
		if err != nil {
			websession.Fail(w, 503, "创作者回合账本暂不可用")
			return
		}
		defer db.Close()
		if r.Method == http.MethodPost {
			c.handleAction(w, r, ctx, db, a)
			return
		}
		if r.URL.Query().Get("view") == "cleanup" && app == "bilibili" {
			offset, parseErr := strconv.Atoi(r.URL.Query().Get("offset"))
			if offset < 0 || (r.URL.Query().Has("offset") && parseErr != nil) {
				websession.Fail(w, 400, "清理记录页码无效")
				return
			}
			records, err := biliCleanupHistory(ctx, db, a.Scope, offset)
			if err != nil {
				websession.Fail(w, 503, "清理记录暂不可读")
				return
			}
			websession.Respond(w, 200, map[string]any{"enabled": false, "account_mid": a.ID,
				"records": records[:min(50, len(records))], "has_more": len(records) > 50})
			return
		}
		if r.URL.Query().Get("view") == "review" {
			c.respondCreatorReview(w, ctx, db, a, r.URL.Query().Get("work_id"))
			return
		}
		settings, err := creatorledger.ReadSettings(ctx, db, a.Scope)
		if err != nil {
			websession.Fail(w, 503, "互动设置暂不可读")
			return
		}
		if r.URL.Query().Get("view") == "settings" {
			websession.Respond(w, 200, settings)
			return
		}
		day, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("date"), time.FixedZone("Asia/Shanghai", 8*60*60))
		if err != nil {
			websession.Fail(w, 400, "请选择执行回合日期")
			return
		}
		limit := 200
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, e := strconv.ParseInt(raw, 10, 32)
			if e != nil || n < 1 {
				websession.Fail(w, 400, "每页回合数应为正整数")
				return
			}
			limit = int(n)
		}
		result, next, err := creatorledger.List(ctx, db, a.Scope, day, r.URL.Query().Get("after"), limit)
		if errors.Is(err, creatorledger.ErrCursor) {
			websession.Fail(w, 400, err.Error())
			return
		}
		if err != nil {
			websession.Fail(w, 503, "回合列表暂不可读")
			return
		}
		out := map[string]any{"rounds": result, "settings": settings, "next": next, "limit": limit, "has_more": next != ""}
		if c.lane(app).ownerWarning.Load() == a.Scope && a.Scope != "" {
			out["owner_warning"] = creatorcoord.ErrBusy.Error()
		}
		if app == "bilibili" {
			if settings.Likes || settings.Replies {
				pos, readErr := creatorledger.ReadBiliScan(ctx, db, a.Scope, settings.Revision)
				if readErr != nil {
					out["scan_warning"] = "本机自动扫描位置暂不可读"
				} else if pos.Updated != 0 {
					out["comment_scan"] = pos
				}
			}
			if pause, active := c.chat.home.biliWorkbench.platformBackoff(time.Now()); active {
				out["platform_retry_at"], out["platform_status"] = pause.Until, pause.Status
			}
		}
		websession.Respond(w, 200, out)
	})
	mux.HandleFunc("GET /api/local/apps/"+app+"/creator-rounds", handle)
	mux.HandleFunc("POST /api/local/apps/"+app+"/creator-rounds", handle)
}

func (c *creatorAutomation) handleAction(w http.ResponseWriter, r *http.Request, ctx context.Context, db *sql.DB, a creatorPlatformAccount) {
	var input struct {
		Action          string              `json:"action"`
		Work            string              `json:"work_id"`
		Likes           *bool               `json:"likes"`
		Replies         *bool               `json:"replies"`
		Keywords        *string             `json:"keywords"`
		Revision        int64               `json:"revision"`
		AccountRevision uint64              `json:"account_revision"`
		Account         string              `json:"account_mid"`
		Round           string              `json:"round_id"`
		Replace         bool                `json:"replace_drafts"`
		Drafts          []creatorReplyDraft `json:"drafts"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	if !websession.Decode(w, r, &input) {
		return
	}
	if input.Work != "" && !validCreatorWorkID(a.App, input.Work) {
		websession.Fail(w, 400, "作品编号无效")
		return
	}
	if input.Action == "cleanup-settings" {
		websession.Fail(w, 409, "空间清理已改为手动，请从作品与发布打开空间清理。")
		return
	}
	if input.Action == "round-cancel" || input.Action == "round-hide" {
		current := a.App == "bilibili" && input.Account == a.ID ||
			a.App == "douyin" && input.AccountRevision == a.Douyin.Revision && c.douyinCheck(ctx, a) == nil
		if !current || !creatorledger.ValidRoundID(input.Round) {
			websession.Fail(w, 409, "请选择当前账号的执行回合")
			return
		}
		if err := creatorledger.ChangeState(ctx, db, a.Scope, input.Round, input.Action); err != nil {
			websession.Fail(w, 409, err.Error())
			return
		}
		websession.Respond(w, 200, map[string]bool{"ok": true})
		return
	}
	if a.App == "douyin" {
		switch input.Action {
		case "review-generate", "review-confirm":
			c.handleDouyinReview(w, ctx, db, a, input.AccountRevision, input.Work, input.Action, input.Drafts, input.Replace)
			return
		}
	}
	if a.App == "bilibili" {
		switch input.Action {
		case "review-generate", "review-confirm":
			c.handleBiliReview(w, ctx, db, a, input.Account, input.Work, input.Action, input.Drafts, input.Replace)
			return
		case "scan", "batch":
			verified, err := c.account(ctx, "bilibili")
			if err != nil || verified.Scope != a.Scope {
				websession.Fail(w, 409, "B 站登录或应用状态暂不可核对，请刷新后重试")
				return
			}
			a = verified
		}
	}
	if input.Action == "settings" {
		if input.Likes == nil || input.Replies == nil {
			websession.Fail(w, 400, "请选择评论自动点赞与自动回复设置")
			return
		}
		if a.App == "douyin" && *input.Likes && !a.Douyin.AutoCommentLikesEnabled {
			websession.Fail(w, 409, "请先开启抖音本人作品评论点赞许可")
			return
		}
		if a.App == "douyin" && *input.Replies && !a.Douyin.RepliesEnabled {
			websession.Fail(w, 409, "请先在抖音账号设置中开启评论回复许可")
			return
		}
		var keywords []string
		if input.Keywords != nil {
			if a.App != "bilibili" || len([]rune(*input.Keywords)) > 1000 {
				websession.Fail(w, 400, "B 站互动关键词最多可填写 1000 个字符")
				return
			}
			if input.Account != a.ID {
				websession.Fail(w, 409, "B 站账号已变化，请刷新后保存关键词")
				return
			}
			keywords = append(keywords, *input.Keywords)
		}
		settings, err := creatorledger.SaveSettings(ctx, db, a.Scope, creatorAutomationSettings{Likes: *input.Likes, Replies: *input.Replies, Revision: input.Revision}, time.Now(), keywords...)
		if err != nil {
			websession.Fail(w, 409, err.Error())
			return
		}
		c.requestWake(a.App)
		websession.Respond(w, 200, settings)
		return
	}
	if input.Action != "scan" && input.Action != "batch" {
		websession.Fail(w, 400, "请选择读取评论或合并到处理回合")
		return
	}
	if input.Action == "batch" && (input.Replies == nil || *input.Replies) {
		websession.Fail(w, 400, "请先生成并审核作品评论草稿")
		return
	}
	if a.App == "bilibili" {
		if pause, active := c.chat.home.biliWorkbench.platformBackoff(time.Now()); active {
			respondCreatorBiliBackoff(w, pause)
			return
		}
	}
	gate := c.lane(a.App).operationGate()
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		websession.Fail(w, http.StatusGatewayTimeout, "等待同步位置超时，本次同步未开始")
		return
	}
	var count int64
	var result creatorCommentScan
	err := func() error {
		defer func() { <-gate }()
		release, claimErr := creatorcoord.Local(a.App, a.ID)
		if claimErr != nil {
			return claimErr
		}
		defer release()
		if err := ctx.Err(); err != nil {
			return err
		}
		if a.App == "bilibili" {
			b := c.chat.home.biliWorkbench
			if pause, active := b.platformBackoff(time.Now()); active {
				return pause
			}
			if !b.interestAccountCurrent(c.chat.home, a) {
				return errors.New("B 站账号或应用状态已变化，请刷新后重试")
			}
		}
		var err error
		result, err = c.collect(ctx, db, a, input.Work, true)
		if err == nil && input.Action == "batch" {
			likes, replies := input.Likes == nil || *input.Likes, input.Replies == nil || *input.Replies
			count, err = creatorledger.QueueManual(ctx, db, a.Scope, input.Work, likes, replies, time.Now(), result.Closed...)
		}
		return err
	}()
	if err != nil {
		var pause biliBackoff
		if errors.As(err, &pause) {
			respondCreatorBiliBackoff(w, pause)
			return
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			websession.Fail(w, http.StatusGatewayTimeout, "评论同步超时或已取消，已同步的记录可在列表中查看")
			return
		}
		websession.Fail(w, 409, err.Error())
		return
	}
	if count > 0 {
		c.requestWake(a.App)
	}
	websession.Respond(w, 200, map[string]any{
		"queued": count, "comments_closed": len(result.Closed),
		"notice_batches": result.NoticeBatches, "has_more": result.HasMore, "scan_progress": result.Progress,
	})
}

func respondCreatorBiliBackoff(w http.ResponseWriter, pause biliBackoff) {
	websession.Respond(w, http.StatusTooManyRequests, map[string]any{
		"error": pause.Error(), "platform_retry_at": pause.Until, "platform_status": pause.Status,
	})
}

func validCreatorWorkID(app, id string) bool {
	return app == "bilibili" && id != "" && biliBV.FindString(id) == id || app == "douyin" && validLocalDouyinCommentID(id)
}

func (c *creatorAutomation) requestWake(app string) {
	select {
	case c.lane(app).wake <- struct{}{}:
	default:
	}
}

func (c *creatorAutomation) run(ctx context.Context, app string) {
	creatorledger.Poll(ctx, c.lane(app).wake, func(call context.Context) time.Time { return c.step(call, app) })
}

func (c *creatorAutomation) step(ctx context.Context, app string) (next time.Time) {
	lane := c.lane(app)
	gate := lane.operationGate()
	select {
	case gate <- struct{}{}:
	default:
		return
	}
	defer func() { <-gate }()
	b := c.chat.home.biliWorkbench
	bili := app == "bilibili"
	if bili {
		if b == nil {
			return
		}
		if _, active := b.platformBackoff(time.Now()); active || b.powerCheck() != nil {
			return
		}
	}
	var a creatorPlatformAccount
	var err error
	if bili {
		a, err = c.localBiliRoundAccount(ctx)
	} else {
		a, err = c.account(ctx, app)
	}
	if err != nil {
		return
	}
	next, err = creatorledger.RunAccount(ctx, a.App, a.ID, creatorLedgerDir(c.chat.home.dataDir), a.Scope, func(db *sql.DB) creatorledger.Driver {
		return creatorledger.Driver{
			Idle: func(ctx context.Context) {
				if !bili || b.onLatestWork == nil || !time.Now().After(lane.nextCatalog) {
					return
				}
				lane.nextCatalog = time.Now().Add(5 * time.Minute)
				if verified, err := c.account(ctx, app); err == nil && verified.Scope == a.Scope {
					_, _ = b.myWorks(ctx, biliWorkbenchInput{Kind: "video", Page: 1, PageSize: 1}, verified.Cookie, verified.ID, verified.Nav)
				}
			},
			Scan: func(scan context.Context) error {
				if bili {
					if !c.canScanBiliComments(scan, db, a.Scope, time.Now()) {
						return nil
					}
					if a.Nav == nil {
						verified, err := c.account(scan, app)
						if err != nil {
							return err
						}
						if verified.Scope != a.Scope {
							return errors.New("B 站账号已切换")
						}
						a = verified
					}
				}
				_, scanErr := c.collect(scan, db, a, "", false)
				if bili {
					if pause, active := b.platformBackoff(time.Now()); active {
						return pause
					}
				} else if scanErr != nil && ctx.Err() == nil {
					_, _ = db.ExecContext(ctx, "UPDATE round SET reason=? WHERE scope=? AND state='pending' AND attempts=0 AND reason=''", scanErr.Error(), a.Scope)
				}
				return nil
			},
			Advance: func(ctx context.Context, s creatorAutomationSettings, r creatorRound) creatorledger.Result {
				return c.advanceResult(ctx, db, a, s, r)
			},
		}
	})
	lane.ownerWarning.Store("")
	if errors.Is(err, creatorcoord.ErrBusy) {
		lane.ownerWarning.Store(a.Scope)
	}
	return
}

type creatorCommentScan struct {
	Closed        []string
	NoticeBatches int
	HasMore       bool
	Progress      string
}

func (c *creatorAutomation) collect(ctx context.Context, db *sql.DB, a creatorPlatformAccount, work string, manual bool) (creatorCommentScan, error) {
	if a.App == "douyin" {
		return c.collectDouyin(ctx, db, a, work, manual)
	}
	b := c.chat.home.biliWorkbench
	var result creatorCommentScan
	collectWork := func(item biliWorkItem) error {
		workCtx := ctx
		if !manual {
			var cancel context.CancelFunc
			workCtx, cancel = context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
		}
		snapshot := biliBrowseComments{}
		observed := time.Now().UnixMilli()
		events, err := b.collectCreatorWork(workCtx, a.Cookie, a.ID, item, nil, &snapshot)
		if err == nil || biliCommentsClosed(err) {
			if saveErr := saveBiliBrowseComments(ctx, db, a.Scope, item.BVID, snapshot, observed, err); saveErr != nil {
				return saveErr
			}
		}
		if saveErr := creatorledger.Collect(ctx, db, a.Scope, events, time.Now()); saveErr != nil {
			return saveErr
		}
		if biliCommentsClosed(err) {
			result.Closed = append(result.Closed, item.BVID)
			return creatorledger.CloseBiliComments(ctx, db, a.Scope, item.BVID)
		}
		return err
	}
	if work != "" {
		err := collectWork(biliWorkItem{BVID: work})
		return result, err
	}
	scanner := creatorledger.BiliScanner{
		Page: func(page, size int) ([]string, bool, error) {
			out, err := b.myWorks(ctx, biliWorkbenchInput{Kind: "video", Page: page, PageSize: size}, a.Cookie, a.ID, a.Nav)
			if err != nil {
				return nil, false, err
			}
			data := biliMap(out)
			items, _ := data["items"].([]biliWorkItem)
			ids := make([]string, 0, len(items))
			for _, item := range items {
				ids = append(ids, item.BVID)
			}
			return ids, data["has_more"] == true, nil
		},
		Visit:  func(id string) error { return collectWork(biliWorkItem{BVID: id}) },
		Paused: b.creatorPlatformPaused,
	}
	err := scanner.Scan(ctx, db, a.Scope, manual)
	return result, err
}

func (b *biliWorkbench) creatorPlatformPaused() bool {
	_, active := b.platformBackoff(time.Now())
	return active
}

func (c *creatorAutomation) advanceResult(ctx context.Context, db *sql.DB, a creatorPlatformAccount, settings creatorAutomationSettings, round creatorRound) creatorledger.Result {
	err := c.advanceRound(ctx, db, a, settings, round)
	result := creatorledger.Result{Err: err}
	if err == nil {
		return result
	}
	switch {
	case errors.Is(err, errBiliDanmakuWriteScheduled):
		result.NextWrite = c.lane(a.App).nextWrite
	case a.App == "bilibili":
		b := c.chat.home.biliWorkbench
		if b.powerCheck() != nil || errors.Is(err, errBiliAppPaused) {
			result.Err, result.Paused = errBiliAppPaused, true
		} else if pause, active := b.platformBackoff(time.Now()); active {
			result.Err, result.Backoff = pause, pause.Until
		}
	case errors.Is(err, errCreatorRoundProgress):
		result.Progress = true
	}
	return result
}

func (c *creatorAutomation) actionAllowed(ctx context.Context, db *sql.DB, a creatorPlatformAccount, round creatorRound, field string, after int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.App == "bilibili" && c.chat.home.biliWorkbench != nil {
		if err := c.chat.home.biliWorkbench.powerCheck(); err != nil {
			return err
		}
	}
	owner, err := c.chat.home.applicationOwner()
	if err != nil || owner.ID != a.Owner || owner.FishID != a.Fish || c.chat.stopping.Load() {
		return errors.New("工作站身份或服务状态已变化")
	}
	if round.Manual && after == 0 {
		return nil
	}
	s, err := creatorledger.ReadSettings(ctx, db, a.Scope)
	if err != nil {
		return err
	}
	if !creatorledger.ActionEnabled(round.Manual, after, field == "like_state" && s.Likes || field == "reply_state" && s.Replies, time.Now()) {
		return errors.New("评论自动互动已关闭")
	}
	return nil
}

func (c *creatorAutomation) advanceRound(ctx context.Context, db *sql.DB, a creatorPlatformAccount, settings creatorAutomationSettings, round creatorRound) error {
	if a.App == "douyin" {
		return c.advanceDouyin(ctx, db, a, settings, round)
	}
	b := c.chat.home.biliWorkbench
	var prior creatorledger.SharedReceipts
	if b.receiptSnapshot != nil {
		var err error
		prior, err = b.receiptSnapshot(a.ID)
		if err != nil {
			return err
		}
	}
	actions := creatorledger.BiliActions{
		Prior: prior, Paused: b.creatorPlatformPaused,
		AllowReplies: func(after int64) error { return c.actionAllowed(ctx, db, a, round, "reply_state", after) },
		Draft: func(ctx context.Context, workID string, events []creatorComment) error {
			vision, cancel := context.WithTimeout(ctx, 110*time.Second)
			work, err := b.creatorReplyContext(vision, c.chat.home, a, workID)
			cancel()
			if err != nil {
				return err
			}
			return c.prepareReplies(ctx, db, a, work, events, nil)
		},
		Perform: func(event creatorComment, field string) error { return c.performBili(ctx, db, a, round, event, field) },
	}
	return actions.Process(ctx, db, a.Scope, round, settings)
}

func (c *creatorAutomation) prepareReplies(ctx context.Context, db *sql.DB, a creatorPlatformAccount, work creatorWorkContext, events []creatorComment, verifiedTargets map[string]creatorReplyTarget) error {
	needsDraft := false
	for _, event := range events {
		needsDraft = needsDraft || event.Draft == ""
	}
	check := func() error {
		if a.App == "douyin" {
			return c.douyinCheck(ctx, a)
		}
		if !c.chat.home.biliWorkbench.interestAccountCurrent(c.chat.home, a) {
			return errors.New("B 站账号已变化")
		}
		return ctx.Err()
	}
	if needsDraft {
		interpretCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
		work, _ = c.chat.loadCreatorUnderstanding(interpretCtx, a, work, true, check)
		cancel()
		if err := check(); err != nil {
			return err
		}
	}
	threads := make(map[string]biliReplyThread)
	return creatorledger.PrepareDrafts(ctx, db, a.Scope, events, func(event creatorComment) (creatorReplyTarget, error) {
		target := verifiedTargets[event.ID]
		if target.ID == "" {
			target = creatorReplyTarget{ID: event.ID, Text: event.Text, Author: creatorEvidenceText(event.Author, 100)}
		}
		if a.App == "bilibili" {
			var err error
			target, err = c.chat.home.biliWorkbench.replyTargetForEvent(ctx, a, event, threads)
			if err != nil {
				state := ""
				switch {
				case biliCommentTargetUnavailable(err):
					if err := creatorledger.MarkBiliUnavailable(ctx, db, a.Scope, event); err != nil {
						return creatorReplyTarget{}, err
					}
					return creatorReplyTarget{}, nil
				case errors.Is(err, errBiliReplyAlreadyAccepted):
					state = "accepted"
				case biliCommentsClosed(err):
					state = "comments_closed"
				case errors.Is(err, errBiliReplyTargetParent):
					state = "skipped"
				default:
					return creatorReplyTarget{}, err
				}
				if err := creatorledger.SaveOutcome(ctx, db, a.Scope, event, "reply_state", state); err != nil {
					return creatorReplyTarget{}, err
				}
				return creatorReplyTarget{}, nil
			}
		}
		return target, nil
	}, func(prompt []creatorReplyTarget) ([]creatorReplyDraft, error) {
		if err := check(); err != nil {
			return nil, err
		}
		replies, err := generateCreatorReplies(ctx, c.chat, a, work, prompt, false)
		if err != nil {
			return nil, err
		}
		return replies, check()
	})
}

var errCreatorRoundActionWithdrawn = errors.New("回合操作已撤回")

func (c *creatorAutomation) performBili(ctx context.Context, db *sql.DB, a creatorPlatformAccount, round creatorRound, event creatorComment, field string) error {
	queued, err := creatorledger.ActionQueued(ctx, db, a.Scope, round.ID, event, field)
	if err != nil || !queued {
		return err
	}
	after := event.ReplyAfter
	if field == "like_state" {
		after = event.LikeAfter
	}
	if event.Danmaku {
		return c.performBiliDanmaku(ctx, db, a, round, event)
	}
	if err := c.actionAllowed(ctx, db, a, round, field, after); err != nil {
		return err
	}
	b := c.chat.home.biliWorkbench
	if pause, active := b.platformBackoff(time.Now()); active {
		return pause
	}
	lane := c.lane(a.App)
	if delay := time.Until(lane.nextWrite); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	action := strings.TrimSuffix(field, "_state")
	text := event.Draft
	if action == "like" {
		text = ""
	}
	input := biliWorkbenchInput{Action: action, Kind: "video", BVID: event.Work, Root: event.Root, Target: event.ID,
		Liked: action == "like", Message: text, RequestID: localCheckpointKey("creator-platform-action-v1", a.Scope, event.Work, event.ID, action),
		expectedMID: a.ID, beforeWrite: func() error {
			if pause, active := b.platformBackoff(time.Now()); active {
				return pause
			}
			if err := c.actionAllowed(ctx, db, a, round, field, after); err != nil {
				return err
			}
			queued, err := creatorledger.ActionQueued(ctx, db, a.Scope, round.ID, event, field)
			if err != nil {
				return err
			}
			if !queued {
				return errCreatorRoundActionWithdrawn
			}
			lane.nextWrite = time.Now().Add(time.Duration(6+rand.IntN(10)) * time.Second)
			return nil
		}}
	b.mu.Lock()
	defer b.mu.Unlock()
	queued, err = creatorledger.ActionQueued(ctx, db, a.Scope, round.ID, event, field)
	if err != nil || !queued {
		return err
	}
	out, err := b.execute(ctx, input)
	if err != nil {
		return err
	}
	receipt := biliMap(out)
	if existing := biliString(receipt["existing_outcome"]); existing != "" {
		return creatorledger.SettleSharedOutcome(ctx, db, a.Scope, round.ID, event, field, existing)
	}
	if receipt["target_unavailable"] == true {
		return creatorledger.MarkBiliUnavailable(ctx, db, a.Scope, event)
	}
	if receipt["comments_closed"] == true {
		return creatorledger.SaveOutcome(ctx, db, a.Scope, event, field, "comments_closed")
	}
	state := "uncertain"
	if receipt["state"] == "not_submitted" {
		if receipt["error"] == errCreatorRoundActionWithdrawn.Error() {
			return nil
		}
		return errors.New(biliString(receipt["error"]))
	}
	if receipt["state"] == "accepted" {
		if action == "reply" && biliMap(receipt["result"])["already_replied"] == true {
			// Any previously visible owner reply is enough to stop automation.
			// Keep the unsent generated text out of the delivered history.
			if _, err := db.ExecContext(ctx, "UPDATE event SET reply_state='accepted',draft='' WHERE scope=? AND work=? AND id=?",
				a.Scope, event.Work, event.ID); err != nil {
				return err
			}
			return nil
		}
		state = "accepted"
	}
	if err := creatorledger.SaveOutcome(ctx, db, a.Scope, event, field, state); err != nil {
		return err
	}
	if pause, active := b.platformBackoff(time.Now()); active {
		return pause
	}
	return nil
}

func generateCreatorReplies(ctx context.Context, chat *localChatService, a creatorPlatformAccount, work creatorWorkContext, comments []creatorReplyTarget, requireAll bool) ([]creatorReplyDraft, error) {
	app := a.App
	if strings.TrimSpace(work.Recognition) == "" {
		return nil, errors.New("作品内容待识别")
	}
	var mediaErr error
	if app == "bilibili" {
		var pending int
		comments, pending = attachBiliReplyImages(ctx, chat.home, a, work.WorkID, comments)
		if pending > 0 && requireAll {
			mediaErr = fmt.Errorf("%d 条评论的图片或动图未能识别：%w", pending, errCreatorCommentImages)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(comments) == 0 {
			return nil, mediaErr
		}
	}
	var model companion.LanguageModel
	var config LocalModelSettings
	var err error
	profile, err := (localAppPersonaStore{dir: chat.home.dataDir}).View(app)
	if err != nil {
		return nil, errors.New("应用内角色设定暂不可读")
	}
	var collected []creatorReplyDraft
	if app == "bilibili" {
		pending := make([]creatorReplyTarget, 0, len(comments))
		for _, comment := range comments {
			answer := biliReplyIdentityAnswer(profile.Persona, comment)
			if answer == "" {
				pending = append(pending, comment)
			} else {
				collected = append(collected, creatorReplyDraft{ID: comment.ID, Text: answer})
			}
		}
		if len(pending) == 0 {
			return collected, mediaErr
		}
		comments = pending
	}
	includeWorkstation := profile.IncludeWorkstation
	if chat.modelFactory != nil {
		config, err = chat.models.View()
		if err == nil {
			model, err = chat.modelFactory()
		}
	} else {
		model, config, err = chat.models.clientSnapshotForRole(localChatModelSelection{}, includeWorkstation)
	}
	if err != nil {
		return nil, errors.New("请先配置工作站聊天模型")
	}
	if client, ok := model.(interface{ CloseIdleConnections() }); ok {
		defer client.CloseIdleConnections()
	}
	call := model.Chat
	if provider, ok := model.(interface {
		ChatJSONObject(context.Context, string, []map[string]string) (string, error)
	}); ok {
		call = provider.ChatJSONObject
	}
	check := chat.models.applicationGuard(app, profile, config, chat.modelFactory == nil)
	ctx = deepseek.WithRequestGuard(ctx, check)
	ctx = deepseek.WithUsageObserver(ctx, chat.creatorTextUsage(config, a, work.WorkID, "replies"))
	request := creatorledger.DraftRequest{App: app, Persona: profile.Persona, IncludeWorkstation: includeWorkstation, RequireAll: requireAll, Work: work, Comments: comments}
	if includeWorkstation {
		request.StationPersona = config.Persona
	}
	return request.Generate(ctx, collected, mediaErr, func(ctx context.Context, purpose, policy string, history []map[string]string) (string, error) {
		if err := check(ctx); err != nil {
			return "", err
		}
		value, callErr := call(deepseek.WithPurpose(ctx, purpose), policy, history)
		if err := check(ctx); err != nil {
			return "", err
		}
		if callErr != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if errors.Is(callErr, context.DeadlineExceeded) {
				return "", context.DeadlineExceeded
			}
			return "", errors.New("评论草稿生成失败：" + deepseek.UserMessage(callErr))
		}

		return value, nil
	})
}
