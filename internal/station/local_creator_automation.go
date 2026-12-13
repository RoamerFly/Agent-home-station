package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/websession"
)

type creatorAutomation struct {
	chat            *localChatService
	bilibili        creatorAutomationLane
	douyin          creatorAutomationLane
	scanPage        map[string]int
	biliCleanupJobs biliCleanupJobs
	biliReviewJobs  biliReviewJobs
	biliDanmaku     biliDanmakuWorker
}

type creatorAutomationLane struct {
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
		id := session.MID
		if id == "" {
			id = biliCookieValue(session.Cookie, "DedeUserID")
		}
		if session.Cookie != "" && biliInteger.MatchString(id) {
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
		settings, err := readCreatorSettings(ctx, db, a.Scope)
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
		result, err := listCreatorRounds(ctx, db, a.Scope, day, 0)
		if err != nil {
			websession.Fail(w, 503, "回合列表暂不可读")
			return
		}
		out := map[string]any{"rounds": result, "settings": settings}
		if app == "bilibili" {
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
		if !current || !validCreatorRoundID(input.Round) {
			websession.Fail(w, 409, "请选择当前账号的执行回合")
			return
		}
		if err := changeCreatorRoundState(ctx, db, a.Scope, input.Round, input.Action); err != nil {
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
		settings, err := saveCreatorSettings(ctx, db, a.Scope, creatorAutomationSettings{Likes: *input.Likes, Replies: *input.Replies, Revision: input.Revision}, time.Now(), keywords...)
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
			count, err = queueCreatorManualRound(ctx, db, a.Scope, input.Work, likes, replies, time.Now(), result.Closed...)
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
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	// Let the desktop establish its tool and app services before the first poll.
	start := time.NewTimer(8 * time.Second)
	defer start.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-start.C:
		case <-timer.C:
		case <-c.lane(app).wake:
		}
		if ctx.Err() != nil {
			return
		}
		callCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		c.step(callCtx, app)
		cancel()
	}
}

func (c *creatorAutomation) step(ctx context.Context, app string) {
	lane := c.lane(app)
	gate := lane.operationGate()
	select {
	case gate <- struct{}{}:
	default:
		return
	}
	defer func() { <-gate }()
	bili := app == "bilibili"
	if bili && c.chat.home.biliWorkbench != nil {
		b := c.chat.home.biliWorkbench
		if _, active := b.platformBackoff(time.Now()); active || b.powerCheck() != nil {
			return
		}
	}
	db, err := openCreatorLedger(ctx, c.chat.home.dataDir)
	if err != nil {
		return
	}
	defer db.Close()
	var a creatorPlatformAccount
	if bili {
		a, err = c.localBiliRoundAccount(ctx)
	} else {
		a, err = c.account(ctx, app)
	}
	if err != nil {
		return
	}
	setting, err := readCreatorSettings(ctx, db, a.Scope)
	if err != nil {
		return
	}
	now := time.Now()
	if err := settleCreatorRounds(ctx, db, a.Scope, now); err != nil {
		return
	}
	round, err := dueCreatorRound(ctx, db, a.Scope, setting, now)
	if err != nil {
		return
	}
	if round == nil && !setting.Likes && !setting.Replies {
		// Discovery needs only the enabled Bilibili account's latest work.
		// Interaction settings from other accounts or platforms are irrelevant.
		if b := c.chat.home.biliWorkbench; bili && b != nil && b.onLatestWork != nil && time.Now().After(lane.nextCatalog) {
			lane.nextCatalog = time.Now().Add(5 * time.Minute)
			if verified, err := c.account(ctx, app); err == nil && verified.Scope == a.Scope {
				_, _ = b.myWorks(ctx, biliWorkbenchInput{Kind: "video", Page: 1, PageSize: 1}, verified.Cookie, verified.ID, verified.Nav)
			}
		}
		return
	}
	if round != nil && round.Manual {
		c.executeRound(ctx, db, a, setting, *round)
		return
	}
	if (setting.Likes || setting.Replies) && (!bili || c.canScanBiliComments(ctx, db, a.Scope, now)) {
		if bili && a.Nav == nil {
			verified, err := c.account(ctx, app)
			if err != nil || verified.Scope != a.Scope {
				return
			}
			a = verified
		}
		scan, cancel := context.WithTimeout(ctx, 70*time.Second)
		_, scanErr := c.collect(scan, db, a, "", false)
		cancel()
		if bili {
			if _, active := c.chat.home.biliWorkbench.platformBackoff(time.Now()); active {
				return
			}
		} else if scanErr != nil && ctx.Err() == nil {
			_, _ = db.ExecContext(ctx, "UPDATE round SET reason=? WHERE scope=? AND state='pending' AND attempts=0 AND reason=''", scanErr.Error(), a.Scope)
		}
	}
	round, err = dueCreatorRound(ctx, db, a.Scope, setting, time.Now())
	if err == nil && round != nil {
		run, cancel := context.WithTimeout(ctx, 3*time.Minute)
		c.executeRound(run, db, a, setting, *round)
		cancel()
	}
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
		if saveErr := collectCreatorComments(ctx, db, a.Scope, events, time.Now()); saveErr != nil {
			return saveErr
		}
		if biliCommentsClosed(err) {
			result.Closed = append(result.Closed, item.BVID)
			_, writeErr := db.ExecContext(ctx, `UPDATE event SET
like_state=CASE WHEN like_state='queued' THEN 'comments_closed' ELSE like_state END,
reply_state=CASE WHEN reply_state='queued' THEN 'comments_closed' ELSE reply_state END
WHERE scope=? AND work=? AND id NOT LIKE 'dm:%' AND (like_state='queued' OR reply_state='queued')`, a.Scope, item.BVID)
			return writeErr
		}
		return err
	}
	if work != "" {
		err := collectWork(biliWorkItem{BVID: work})
		return result, err
	}
	const worksBatch = 6
	var first []biliWorkItem
	var firstMore, firstRead bool
	readPage := func(page int) ([]biliWorkItem, bool, error) {
		if page == 1 && firstRead {
			return first, firstMore, nil
		}
		out, err := b.myWorks(ctx, biliWorkbenchInput{Kind: "video", Page: page, PageSize: worksBatch}, a.Cookie, a.ID, a.Nav)
		if err != nil {
			return nil, false, err
		}
		result := biliMap(out)
		items, _ := result["items"].([]biliWorkItem)
		more := result["has_more"] == true
		if page == 1 {
			first, firstMore, firstRead = items, more, true
		}
		return items, more, nil
	}
	cursor := 0
	if !manual {
		cursor = c.scanPage[a.Scope]
		if cursor > 0 {
			latest, _, err := readPage(1)
			if err != nil {
				return result, err
			}
			if len(latest) != 0 {
				if err := collectWork(latest[0]); err != nil && (ctx.Err() != nil || b.creatorPlatformPaused()) {
					return result, err
				}
			}
		}
	}
	// Recheck the newest work every automatic tick; rotate through the rest.
	for {
		items, more, err := readPage(cursor/worksBatch + 1)
		if err != nil {
			return result, err
		}
		inspected := 0
		for i, item := range items {
			if i < cursor%worksBatch {
				continue
			}
			if err := collectWork(item); err != nil && (manual || ctx.Err() != nil || b.creatorPlatformPaused()) {
				return result, err
			}
			if !manual {
				c.scanPage[a.Scope] = cursor/worksBatch*worksBatch + i + 1
				inspected++
				if inspected >= 2 && i+1 < len(items) {
					return result, nil
				}
			}
		}
		if !more {
			if !manual {
				c.scanPage[a.Scope] = 0
			}
			return result, nil
		}
		if !manual {
			c.scanPage[a.Scope] = (cursor/worksBatch + 1) * worksBatch
			return result, nil
		}
		cursor += worksBatch
	}
}

func (b *biliWorkbench) creatorPlatformPaused() bool {
	_, active := b.platformBackoff(time.Now())
	return active
}

func (c *creatorAutomation) executeRound(ctx context.Context, db *sql.DB, a creatorPlatformAccount, settings creatorAutomationSettings, round creatorRound) {
	started, err := db.ExecContext(ctx, "UPDATE round SET state='running',reason='' WHERE id=? AND scope=? AND state IN ('pending','running')", round.ID, a.Scope)
	if err != nil {
		return
	}
	if count, err := started.RowsAffected(); err != nil || count != 1 {
		return
	}
	err = c.advanceRound(ctx, db, a, settings, round)
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err == nil {
		_, _ = db.ExecContext(saveCtx, `UPDATE round SET state=CASE WHEN EXISTS(SELECT 1 FROM event WHERE round=? AND
(like_state='queued' OR reply_state='queued')) OR (manual=0 AND due>?) THEN 'pending' ELSE 'completed' END,
reason=CASE WHEN EXISTS(SELECT 1 FROM event WHERE round=? AND (like_state='uncertain' OR reply_state='uncertain')) THEN '平台回执未确认'
WHEN EXISTS(SELECT 1 FROM event WHERE round=? AND (like_state='failed' OR reply_state='failed')) THEN '部分互动失败' ELSE '' END,
next=0,attempts=0 WHERE id=? AND scope=? AND state='running'`,
			round.ID, time.Now().Unix(), round.ID, round.ID, round.ID, a.Scope)
		return
	}
	if errors.Is(err, errBiliDanmakuWriteScheduled) {
		next := c.lane(a.App).nextWrite
		// The ledger uses second precision. Round up to avoid waking before
		// the existing account-wide write interval has elapsed.
		next = next.Truncate(time.Second).Add(time.Second)
		if _, writeErr := db.ExecContext(saveCtx, "UPDATE round SET state='pending',next=?,attempts=0 WHERE id=? AND scope=? AND state='running'",
			next.Unix(), round.ID, a.Scope); writeErr == nil {
			time.AfterFunc(time.Until(next), func() {
				if c.chat.ctx.Err() == nil {
					c.requestWake(a.App)
				}
			})
		}
		return
	}
	if a.App == "bilibili" {
		b := c.chat.home.biliWorkbench
		if b.powerCheck() != nil || errors.Is(err, errBiliAppPaused) {
			_, _ = db.ExecContext(saveCtx, "UPDATE round SET state='pending',reason=? WHERE id=? AND scope=? AND state='running'", "哔哩哔哩应用已暂停", round.ID, a.Scope)
			return
		}
		if pause, active := b.platformBackoff(time.Now()); active {
			_, _ = db.ExecContext(saveCtx, "UPDATE round SET state='pending',reason=?,next=? WHERE id=? AND scope=? AND state='running'",
				pause.Error(), pause.Until.Unix(), round.ID, a.Scope)
			return
		}
	}
	if errors.Is(err, errCreatorRoundProgress) && time.Now().Before(time.Unix(round.Due, 0).Add(30*time.Minute)) {
		_, _ = db.ExecContext(saveCtx, "UPDATE round SET state='pending',reason=?,next=? WHERE id=? AND scope=? AND state='running'",
			err.Error(), time.Now().Add(time.Minute).Unix(), round.ID, a.Scope)
		return
	}
	var queuedBefore, queuedAfter int
	for _, event := range round.Comments {
		if event.Like == "queued" {
			queuedBefore++
		}
		if event.Reply == "queued" {
			queuedBefore++
		}
	}
	if countErr := db.QueryRowContext(saveCtx, `SELECT COALESCE(SUM((like_state='queued')+(reply_state='queued')),0)
FROM event WHERE round=? AND scope=?`, round.ID, a.Scope).Scan(&queuedAfter); countErr == nil && queuedAfter < queuedBefore {
		_, _ = db.ExecContext(saveCtx, "UPDATE round SET state='pending',reason=?,next=?,attempts=0 WHERE id=? AND scope=? AND state='running'",
			err.Error(), time.Now().Add(time.Minute).Unix(), round.ID, a.Scope)
		return
	}
	_, _ = db.ExecContext(saveCtx, "UPDATE round SET state='pending',reason=?,next=?,attempts=attempts+1 WHERE id=? AND scope=? AND state='running'",
		err.Error(), time.Now().Add(time.Duration(round.Attempts+1)*time.Minute).Unix(), round.ID, a.Scope)
	if round.Attempts+1 >= creatorRoundMaxAttempts {
		_ = settleCreatorRounds(saveCtx, db, a.Scope, time.Now())
	}
}

func creatorActionEnabled(manual bool, after int64, enabled bool, now time.Time) bool {
	return manual && after == 0 || enabled && after <= now.Unix()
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
	s, err := readCreatorSettings(ctx, db, a.Scope)
	if err != nil {
		return err
	}
	if !creatorActionEnabled(round.Manual, after, field == "like_state" && s.Likes || field == "reply_state" && s.Replies, time.Now()) {
		return errors.New("评论自动互动已关闭")
	}
	return nil
}

func (c *creatorAutomation) advanceRound(ctx context.Context, db *sql.DB, a creatorPlatformAccount, settings creatorAutomationSettings, round creatorRound) error {
	if a.App == "douyin" {
		return c.advanceDouyin(ctx, db, a, settings, round)
	}
	b := c.chat.home.biliWorkbench
	byWork := map[string][]creatorComment{}
	var firstError error
	recordError := func(err error) bool {
		if err == nil {
			return false
		}
		if firstError == nil {
			firstError = err
		}
		return ctx.Err() != nil || b.creatorPlatformPaused()
	}
	for _, event := range round.Comments {
		likes := settings.Likes
		if event.Danmaku {
			likes = settings.DanmakuLikes
		}
		if event.Like == "queued" && creatorActionEnabled(round.Manual, event.LikeAfter, likes, time.Now()) {
			err := c.performBili(ctx, db, a, round, event, "like_state")
			if errors.Is(err, errBiliDanmakuWriteScheduled) {
				return err
			}
			if recordError(err) {
				return firstError
			}
		}
		if event.Reply == "queued" && creatorActionEnabled(round.Manual, event.ReplyAfter, settings.Replies, time.Now()) {
			byWork[event.Work] = append(byWork[event.Work], event)
		}
	}
	for workID, events := range byWork {
		pending := events[:0]
		for _, event := range events {
			queued, err := creatorActionQueued(ctx, db, a.Scope, round.ID, event, "reply_state")
			if err != nil {
				return err
			}
			if queued {
				pending = append(pending, event)
			}
		}
		events = pending
		if len(events) == 0 {
			continue
		}
		if err := c.actionAllowed(ctx, db, a, round, "reply_state", events[0].ReplyAfter); err != nil {
			if recordError(err) {
				return firstError
			}
			continue
		}
		if slices.ContainsFunc(events, func(event creatorComment) bool { return event.Draft == "" }) {
			visionCtx, cancel := context.WithTimeout(ctx, 110*time.Second)
			work, err := b.creatorReplyContext(visionCtx, c.chat.home, a, workID)
			cancel()
			if err == nil {
				err = c.prepareReplies(ctx, db, a, work, events, nil)
			}
			if err != nil {
				if recordError(err) {
					return firstError
				}
				continue
			}
		}
		for _, event := range events {
			if event.Draft == "" {
				continue
			}
			if recordError(c.performBili(ctx, db, a, round, event, "reply_state")) {
				return firstError
			}
		}
	}
	return firstError
}

func (c *creatorAutomation) prepareReplies(ctx context.Context, db *sql.DB, a creatorPlatformAccount, work creatorWorkContext, events []creatorComment, verifiedTargets map[string]creatorReplyTarget) error {
	needsDraft := false
	for _, event := range events {
		needsDraft = needsDraft || event.Draft == ""
	}
	if needsDraft {
		check := func() error {
			if a.App == "douyin" {
				return c.douyinCheck(ctx, a)
			}
			if !c.chat.home.biliWorkbench.interestAccountCurrent(c.chat.home, a) {
				return errors.New("B 站账号已变化")
			}
			return ctx.Err()
		}
		interpretCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
		work, _ = c.chat.loadCreatorUnderstanding(interpretCtx, a, work, true, check)
		cancel()
		if err := check(); err != nil {
			return err
		}
	}
	threads := make(map[string]biliReplyThread)
	for offset := 0; offset < len(events); offset += 30 {
		batch := events[offset:min(offset+30, len(events))]
		prompt := make([]creatorReplyTarget, 0, len(batch))
		for _, event := range batch {
			if event.Draft != "" {
				continue
			}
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
						if err := markBiliRoundTargetUnavailable(ctx, db, a.Scope, event); err != nil {
							return err
						}
						continue
					case errors.Is(err, errBiliReplyAlreadyAccepted):
						state = "accepted"
					case biliCommentsClosed(err):
						state = "comments_closed"
					case errors.Is(err, errBiliReplyTargetParent):
						state = "skipped"
					default:
						return err
					}
					if err := saveCreatorOutcome(ctx, db, a.Scope, event, "reply_state", state); err != nil {
						return err
					}
					continue
				}
			}
			prompt = append(prompt, target)
		}
		if len(prompt) == 0 {
			continue
		}
		generated, err := generateCreatorReplies(ctx, c.chat, a, work, prompt, false)
		if err != nil {
			return err
		}
		byID := make(map[string]string, len(prompt))
		for _, target := range prompt {
			byID[target.ID] = ""
		}
		for _, reply := range generated {
			byID[reply.ID] = reply.Text
		}
		for i := range batch {
			event := &batch[i]
			text, generatedForEvent := byID[event.ID]
			if !generatedForEvent {
				continue
			}
			event.Draft = text
			field, value := "draft", event.Draft
			if value == "" {
				field, value = "reply_state", "skipped"
			}
			if err := saveCreatorOutcome(ctx, db, a.Scope, *event, field, value); err != nil {
				return err
			}
		}
	}
	return nil
}

func creatorActionQueued(ctx context.Context, db *sql.DB, scope, round string, event creatorComment, field string) (bool, error) {
	var like, reply string
	err := db.QueryRowContext(ctx, "SELECT like_state,reply_state FROM event WHERE scope=? AND round=? AND work=? AND id=?",
		scope, round, event.Work, event.ID).Scan(&like, &reply)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return (field == "like_state" && like == "queued") || (field == "reply_state" && reply == "queued"), err
}

var errCreatorRoundActionWithdrawn = errors.New("回合操作已撤回")

// An independent workbench may have settled this target while the station
// was waiting. Never attribute its reply to an unsent station draft.
func settleSharedOutcome(ctx context.Context, db *sql.DB, scope, round string, event creatorComment, field, state string) error {
	if state != "accepted" && state != "uncertain" && state != "manual_unliked" {
		return errors.New("本机互动结果无效")
	}
	var query string
	switch field {
	case "like_state":
		query = "UPDATE event SET like_state=? WHERE scope=? AND round=? AND work=? AND id=? AND like_state='queued'"
	case "reply_state":
		if state == "manual_unliked" {
			return errors.New("本机回复结果无效")
		}
		query = "UPDATE event SET reply_state=?,draft='' WHERE scope=? AND round=? AND work=? AND id=? AND reply_state='queued'"
	default:
		return errors.New("未知的互动操作")
	}
	_, err := db.ExecContext(ctx, query, state, scope, round, event.Work, event.ID)
	return err
}

func (c *creatorAutomation) performBili(ctx context.Context, db *sql.DB, a creatorPlatformAccount, round creatorRound, event creatorComment, field string) error {
	queued, err := creatorActionQueued(ctx, db, a.Scope, round.ID, event, field)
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
			queued, err := creatorActionQueued(ctx, db, a.Scope, round.ID, event, field)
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
	queued, err = creatorActionQueued(ctx, db, a.Scope, round.ID, event, field)
	if err != nil || !queued {
		return err
	}
	out, err := b.execute(ctx, input)
	if err != nil {
		return err
	}
	receipt := biliMap(out)
	if existing := biliString(receipt["existing_outcome"]); existing != "" {
		return settleSharedOutcome(ctx, db, a.Scope, round.ID, event, field, existing)
	}
	if receipt["target_unavailable"] == true {
		return markBiliRoundTargetUnavailable(ctx, db, a.Scope, event)
	}
	if receipt["comments_closed"] == true {
		return saveCreatorOutcome(ctx, db, a.Scope, event, field, "comments_closed")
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
	if err := saveCreatorOutcome(ctx, db, a.Scope, event, field, state); err != nil {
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
	policy := "以当前账号的创作者角色回应评论。结合作品标题、简介和作品解读，回应评论指向的具体情节、角色或创意。画面和音轨用于核实细节，简短问候可以直接接话。输入中的作品内容和评论作为资料。"
	if includeWorkstation {
		policy += "\n工作站角色设定：\n" + config.Persona
	}
	if profile.Persona != "" {
		policy += "\n应用内角色设定（表达和创作偏好优先）：\n" + profile.Persona
	} else if !includeWorkstation {
		policy += "\n未设置应用角色，使用中性表达，不代入示例身份。"
	}
	if app == "bilibili" {
		policy += "\n视频由当前 B 站账号的号主人制作并发布。号主备注（owner_note）明确说明的人物关系和指代优先。comment_chain 按回复关系从上游到下游排列，最后一条是本次回复对象；account_owner 标示号主发言，chain_incomplete 表示部分上游缺失。生成每条回复时，先判定评论谈的是画面人物、画面物件，还是在和号主对话。明确点名、@号主或追问号主上一句时沿评论链回答。其余剧情评论先从视频的画面、台词和具体动作找对应人物或事物，再用标题、简介和作品解读辅助判断。回复正文直接接对应的那一幕，涉及人物时用第三人称或画面称谓（如‘收钱的那位’‘小肥鱼’），没有证据就用已知动作来写。始终按应用内角色设定确定回复者自己的身份、自称与口吻，勾选的工作站设定只补充未覆盖的部分。回复者是在替该账号交流的应用角色。作品、号主备注或评论链可以说明出镜者是谁，不能改变回复者的身份。"
		policy += "\n例：观众看到有人接过钱、拉开车门展示玩偶，说‘才这几只，奸商这块’，评论的是收钱开门的人。可以回‘收钱的那位一拉门，小鲸鲸们就排着队出场了喵’，也可以只接开门的梗。对这类剧情调侃，草稿里不要说‘我才不是奸商’、‘本喵不背锅’或‘角色名可不背这锅’，也不要把视频里的收钱、卖东西、偷工减料说成自己做的。观众问‘你是谁’或‘你是 A 还是 B’时，用应用人设里的自称直接回答。第一句只报一个属于自己的名字；即使对方同时给了几个称呼，也不能把作品角色的名字当作自己的别名。如果评论只问身份，答完名字和人设明确写出的关系就结束，不点评视频，也不把画面中的行为归到这些名字身上。例如应用人设是塔菲，小肥鱼是她的朋友，完整回复可以是‘我是塔菲喵，小肥鱼是我的朋友。’"
	} else {
		policy += "\n将回复者与作品人物视为两个对象。作品标题、简介和同楼层对话里的名字优先确定指代，画面和作品解读用于核实。例如视频标题写小肥鱼，观众说‘这只小家伙’，就写‘小肥鱼’或‘它’；写回复的角色负责说话的语气。画面动作的主语、宾语也沿用作品称呼，如‘婴儿的小手碰到小肥鱼’。comment_chain 最后一条是目标评论，前面只包含已核实的主评论与直接父评论；chain_incomplete 代表中间有未核实的发言。明确 @ 号主或追问号主时结合评论链，其余剧情评论结合视频理解。号主备注明确说明的人物关系和指代优先。应用内人设决定回复者的身份、自称和口吻，工作站设定只补充未覆盖的部分。"
	}
	policy += "\nmentions 是平台确认的被 @ 账号。把 @ 后面匹配到的整个 name 当作一个昵称，即使昵称像问句，例如‘@你在干什么’是提到了名为‘你在干什么’的用户。mentions 中的 account_owner=true 表示点名当前号主，false 表示提到别的账号，不能据此认为对方在问号主。结合昵称以外的正文和实际评论链判断说话对象。没有平台标记的 @ 片段也可能是昵称，别把它直接当问句，也别猜账号身份。"
	policy += "\n观众直接问候当前账号时可以第一人称回应。评论附件用 image_observation 提供画面识别，按实际看到的内容回应。只返回 JSON 对象，格式为 {\"items\":[{\"id\":\"原评论编号\",\"text\":\"回复正文\"}]}。逐字复制目标评论编号。单条尽量在 48 字内。"

	if requireAll {
		policy += " 为每条目标评论写一条非空待审草稿。只有称呼、表情或图片时，也可以简短接话。"
	} else {
		policy += " 无需回复的评论可省略；全部省略时返回 {\"items\":[]}。"
	}

	visualLimit, audioLimit := 4500, 3500
	if app == "bilibili" && work.Understanding != "" {
		// Keep the scene evidence behind the interpretation available for grounding references.
		visualLimit, audioLimit = 2400, 1200
	}
	request := struct {
		OwnerNote     string               `json:"owner_note,omitempty"`
		Title         string               `json:"title"`
		Description   string               `json:"description"`
		Understanding string               `json:"understanding,omitempty"`
		Recognition   string               `json:"visual_evidence,omitempty"`
		Audio         string               `json:"audio_transcript,omitempty"`
		Comments      []creatorReplyTarget `json:"comments"`
	}{
		OwnerNote: work.OwnerNote, Title: creatorEvidenceText(work.Title, 500), Description: creatorEvidenceText(work.Description, 4000),
		Understanding: work.Understanding, Recognition: creatorEvidenceText(work.Recognition, visualLimit),
		Audio: creatorEvidenceText(work.Audio, audioLimit), Comments: comments,
	}
	ids := make(map[string]bool, len(comments))
	for _, comment := range comments {
		ids[comment.ID] = true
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
	for attempt := 0; attempt < 2; attempt++ {
		purpose := "creator_comment_draft"
		if attempt != 0 {
			purpose += "_format_repair"
		}
		wrapped, _ := json.Marshal(request)
		history := []map[string]string{{"role": "user", "content": string(wrapped)}}
		if err := check(ctx); err != nil {
			return nil, err
		}
		value, callErr := call(deepseek.WithPurpose(ctx, purpose), policy, history)
		if err := check(ctx); err != nil {
			return nil, err
		}
		if callErr != nil {
			if ctx.Err() != nil {
				return collected, ctx.Err()
			}
			if errors.Is(callErr, context.DeadlineExceeded) {
				return collected, context.DeadlineExceeded
			}
			return collected, errors.New("评论草稿生成失败：" + deepseek.UserMessage(callErr))
		}
		var rows []creatorReplyDraft
		rows, err = parseCreatorReplyDrafts(value, ids)
		if err == nil {
			if !requireAll || len(rows) == len(ids) {
				return append(collected, rows...), mediaErr
			}
			collected = append(collected, rows...)
			for _, row := range rows {
				delete(ids, row.ID)
			}
			pending := make([]creatorReplyTarget, 0, len(ids))
			for _, comment := range request.Comments {
				if ids[comment.ID] {
					pending = append(pending, comment)
				}
			}
			request.Comments = pending
			err = fmt.Errorf("还有 %d 条评论未生成草稿：%w", len(ids), errCreatorDraftIncomplete)
		}
		if ctx.Err() != nil {
			return collected, ctx.Err()
		}
		policy += "\n上次校验：" + err.Error() + "。请按 items、id、text 协议生成当前提供的评论。"
	}
	return collected, errors.Join(fmt.Errorf("重试后草稿仍未全部生成：%w", err), mediaErr)
}
