package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/biliplatform"
	"wechat-bot/internal/workbench/creatorcoord"
	"wechat-bot/internal/workbench/creatorledger"
)

const biliDanmakuRoute = "/api/local/apps/bilibili/danmaku-likes"

var errBiliDanmakuWriteScheduled = creatorledger.ErrWriteScheduled

type biliDanmakuBatch struct {
	ID      string   `json:"id"`
	Month   string   `json:"month"`
	State   string   `json:"state"`
	From    int64    `json:"from"`
	Until   int64    `json:"until"`
	Works   []string `json:"works"`
	Cursor  int      `json:"cursor"`
	Errors  int      `json:"errors"`
	Limited int      `json:"limited"`
	Reason  string   `json:"reason,omitempty"`
}

type biliDanmakuWorker struct {
	mu sync.Mutex // protects batch changes, never held during network discovery
	// The following fields belong to the scan worker goroutine.
	account                               creatorPlatformAccount
	verifyAt, autoAt, catalogAt, manualAt time.Time
	autoWorks                             []string
	autoCursor                            int
}

func readBiliDanmakuBatch(ctx context.Context, db creatorledger.SettingsReader, scope string) (biliDanmakuBatch, error) {
	var job biliDanmakuBatch
	var raw string
	err := db.QueryRowContext(ctx, "SELECT data FROM bili_danmaku_batch WHERE scope=?", scope).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return job, nil
	}
	if err != nil {
		return job, err
	}
	err = json.Unmarshal([]byte(raw), &job)
	return job, err
}

func writeBiliDanmakuBatch(ctx context.Context, tx *sql.Tx, scope string, job biliDanmakuBatch) error {
	raw, err := json.Marshal(job)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO bili_danmaku_batch(scope,data) VALUES(?,?) ON CONFLICT(scope) DO UPDATE SET data=excluded.data", scope, string(raw))
	return err
}

func biliDanmakuBatchStatus(ctx context.Context, db *sql.DB, scope string, job biliDanmakuBatch) (map[string]any, error) {
	var total, accepted, already, pending, unavailable, failed int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*),
 COALESCE(SUM(e.like_state='accepted' AND e.operation='dm-liked' AND NOT t.already),0),
 COALESCE(SUM(e.like_state='accepted' AND (e.operation<>'dm-liked' OR t.already)),0),
 COALESCE(SUM(e.like_state='queued'),0),
 COALESCE(SUM(e.like_state='unavailable'),0),
 COALESCE(SUM(e.like_state IN ('failed','uncertain','cancelled')),0)
 FROM bili_danmaku_batch_target t JOIN event e ON e.scope=t.scope AND e.work=t.work AND e.id=t.id
 WHERE t.scope=? AND t.batch=?`, scope, job.ID).Scan(&total, &accepted, &already, &pending, &unavailable, &failed)
	if err != nil {
		return nil, err
	}
	state := job.State
	if state == "scanned" {
		switch {
		case pending > 0:
			state = "liking"
		case failed > 0 || unavailable > 0 || job.Errors > 0 || job.Limited > 0:
			state = "partial"
		default:
			state = "completed"
		}
	}
	return map[string]any{"id": job.ID, "month": job.Month, "state": state, "from": job.From, "until": job.Until,
		"works": len(job.Works), "scanned": job.Cursor, "scan_errors": job.Errors, "limited": job.Limited,
		"total": total, "liked": accepted, "already": already, "pending": pending, "unavailable": unavailable, "failed": failed, "reason": job.Reason}, nil
}

func (c *creatorAutomation) biliDanmakuRoutes(owner *websession.Store, mux *http.ServeMux) {
	handle := owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		w.Header().Set("Cache-Control", "no-store")
		a, err := c.localBiliRoundAccount(ctx)
		if err != nil {
			websession.Fail(w, 409, "请先连接 B 站账号")
			return
		}
		b := c.chat.home.biliWorkbench
		db, err := openCreatorLedger(ctx, c.chat.home.dataDir)
		if err != nil {
			websession.Fail(w, 503, "创作者回合账本暂不可用")
			return
		}
		defer db.Close()
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
			var in struct {
				Action, Month, ID string
				Account           string `json:"account_mid"`
				Enabled           *bool  `json:"enabled"`
			}
			if !websession.Decode(w, r, &in) {
				return
			}
			if a.ID != in.Account || b == nil || !b.interestAccountCurrent(c.chat.home, a) {
				websession.Fail(w, 409, "B 站账号或应用状态已变化")
				return
			}
			c.biliDanmaku.mu.Lock()
			job, err := readBiliDanmakuBatch(ctx, db, a.Scope)
			if err == nil {
				err = changeBiliDanmaku(ctx, db, a.Scope, job, in.Action, in.Month, in.ID, in.Enabled, time.Now())
			}
			c.biliDanmaku.mu.Unlock()
			if err != nil {
				websession.Fail(w, 409, err.Error())
				return
			}
			c.requestWake("bilibili")
		}
		setting, err := creatorledger.ReadSettings(ctx, db, a.Scope)
		if err != nil {
			websession.Fail(w, 503, "弹幕点赞设置暂不可读")
			return
		}
		job, err := readBiliDanmakuBatch(ctx, db, a.Scope)
		if err != nil {
			websession.Fail(w, 503, "弹幕补跑进度暂不可读")
			return
		}
		out := map[string]any{"enabled": setting.DanmakuLikes, "since": setting.DanmakuSince}
		if job.ID != "" {
			status, err := biliDanmakuBatchStatus(ctx, db, a.Scope, job)
			if err != nil {
				websession.Fail(w, 503, "弹幕补跑结果暂不可读")
				return
			}
			out["batch"] = status
		}
		if b != nil {
			if pause, active := b.platformBackoff(time.Now()); active {
				out["retry_at"] = pause.Until
			}
		}
		websession.Respond(w, 200, out)
	})
	mux.HandleFunc("GET "+biliDanmakuRoute, handle)
	mux.HandleFunc("POST "+biliDanmakuRoute, handle)
}

func changeBiliDanmaku(ctx context.Context, db *sql.DB, scope string, job biliDanmakuBatch, action, month, id string, enabled *bool, now time.Time) error {
	switch action {
	case "settings":
		if enabled == nil {
			return errors.New("请选择是否开启弹幕自动点赞")
		}
	case "start":
		if !biliRequestID.MatchString(id) {
			return errors.New("弹幕任务编号无效")
		}
		if job.ID == id {
			return nil
		}
		if job.ID != "" && job.State != "cancelled" {
			status, err := biliDanmakuBatchStatus(ctx, db, scope, job)
			if err != nil {
				return err
			}
			if status["state"] == "scanning" || status["state"] == "liking" {
				return errors.New("已有弹幕补跑任务在执行")
			}
		}
		start, err := time.ParseInLocation("2006-01", month, biliDanmakuZone)
		if err != nil || start.Format("2006-01") != month || start.After(now) {
			return errors.New("请选择当前或过去的月份")
		}
		job = biliDanmakuBatch{ID: id, Month: month, State: "scanning", From: start.Unix(),
			Until: min(now.Unix()+1, start.AddDate(0, 1, 0).Unix())}
	case "cancel":
		if id == "" || id != job.ID {
			return errors.New("弹幕补跑任务已变化")
		}
		job.State = "cancelled"
	default:
		return errors.New("未知弹幕点赞操作")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if action == "settings" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO bili_danmaku_settings(scope,enabled,since) VALUES(?,?,?)
 ON CONFLICT(scope) DO UPDATE SET enabled=excluded.enabled,since=excluded.since WHERE enabled<>excluded.enabled`, scope, *enabled, now.Unix()); err != nil {
			return err
		}
		if !*enabled {
			_, err = tx.ExecContext(ctx, `UPDATE event SET like_state='off' WHERE scope=? AND id LIKE 'dm:%' AND like_state='queued'
 AND round IN (SELECT id FROM round WHERE scope=? AND manual=0)`, scope, scope)
		}
	} else {
		if action == "cancel" {
			_, err = tx.ExecContext(ctx, `UPDATE event SET like_state='cancelled' WHERE scope=? AND like_state='queued'
 AND (work,id) IN (SELECT work,id FROM bili_danmaku_batch_target WHERE scope=? AND batch=?)`, scope, scope, job.ID)
			if err != nil {
				return err
			}
		}
		err = writeBiliDanmakuBatch(ctx, tx, scope, job)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Historical backfill already reads several Bilibili endpoints per work.
// Space only automatic comment discovery while the batch scans. Due rounds
// and explicit comment actions still run, as does the shared platform backoff.
func (c *creatorAutomation) canScanBiliComments(ctx context.Context, db *sql.DB, scope string, now time.Time) bool {
	lane := c.lane("bilibili")
	job, err := readBiliDanmakuBatch(ctx, db, scope)
	if err != nil || job.State != "scanning" {
		lane.nextCommentScan = time.Time{}
		return true
	}
	if lane.nextCommentScan.IsZero() {
		lane.nextCommentScan = now.Add(5 * time.Minute)
		return false
	}
	if now.Before(lane.nextCommentScan) {
		return false
	}
	lane.nextCommentScan = now.Add(5 * time.Minute)
	return true
}

func (c *creatorAutomation) runBiliDanmaku(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.stepBiliDanmaku(ctx)
		}
	}
}

func (c *creatorAutomation) stepBiliDanmaku(parent context.Context) {
	b := c.chat.home.biliWorkbench
	if b == nil || b.savedSession().Cookie == "" || b.powerCheck() != nil || b.creatorPlatformPaused() {
		return
	}
	worker := &c.biliDanmaku
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	a, err := c.localBiliRoundAccount(ctx)
	if err != nil {
		return
	}
	db, err := openCreatorLedger(ctx, c.chat.home.dataDir)
	if err != nil {
		return
	}
	defer db.Close()
	job, err := readBiliDanmakuBatch(ctx, db, a.Scope)
	if err != nil {
		return
	}
	setting, err := creatorledger.ReadSettings(ctx, db, a.Scope)
	manual := job.State == "scanning"
	now := time.Now()
	if err != nil || manual && now.Before(worker.manualAt) || !manual && (!setting.DanmakuLikes || now.Before(worker.autoAt)) {
		return
	}
	gate := c.lane("bilibili").operationGate()
	select {
	case gate <- struct{}{}:
		defer func() {
			<-gate
			if manual {
				c.requestWake("bilibili")
			}
		}()
	default:
		return
	}
	release, err := creatorcoord.Local("bilibili", a.ID)
	if err != nil {
		return
	}
	defer release()
	if worker.account.Scope != a.Scope || worker.account.Cookie != a.Cookie || now.After(worker.verifyAt) {
		verified, err := c.account(ctx, "bilibili")
		if err != nil || verified.Scope != a.Scope || verified.Cookie != a.Cookie {
			if manual {
				worker.manualAt = now.Add(time.Minute)
			}
			return
		}
		if worker.account.Scope != a.Scope || worker.account.Cookie != a.Cookie {
			worker.autoWorks, worker.autoCursor, worker.catalogAt = nil, 0, time.Time{}
		}
		worker.account, worker.verifyAt = verified, now.Add(5*time.Minute)
	}
	a = worker.account
	if !b.interestAccountCurrent(c.chat.home, a) {
		return
	}
	if manual {
		if job.Works == nil {
			works, err := b.biliDanmakuCatalog(ctx, a)
			if err != nil {
				worker.manualAt = now.Add(30 * time.Second)
			}
			c.recordBiliDanmakuScan(ctx, db, a.Scope, job, works, nil, false, err)
			return
		}
		if job.Cursor >= len(job.Works) {
			return
		}
		events, limited, readErr := b.collectBiliDanmaku(ctx, a, job.Works[job.Cursor], job.Month, job.From, job.Until)
		if !b.interestAccountCurrent(c.chat.home, a) {
			return
		}
		c.recordBiliDanmakuScan(ctx, db, a.Scope, job, nil, events, limited, readErr)
		return
	}
	worker.autoAt = now.Add(15 * time.Second)
	if now.After(worker.catalogAt) {
		works, err := b.biliDanmakuCatalog(ctx, a)
		if err != nil {
			worker.autoAt = now.Add(time.Minute)
			return
		}
		worker.autoWorks, worker.catalogAt = works, now.Add(10*time.Minute)
	}
	if len(worker.autoWorks) == 0 {
		return
	}
	index := worker.autoCursor % len(worker.autoWorks)
	worker.autoCursor = (index + 1) % len(worker.autoWorks)
	events, _, _ := b.collectBiliDanmaku(ctx, a, worker.autoWorks[index], "", setting.DanmakuSince, now.Unix()+1)
	if len(events) > 0 && b.interestAccountCurrent(c.chat.home, a) && creatorledger.Collect(ctx, db, a.Scope, events, now) == nil {
		c.requestWake("bilibili")
	}
}

func (b *biliWorkbench) biliDanmakuCatalog(ctx context.Context, a creatorPlatformAccount) ([]string, error) {
	works := []string{}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		out, err := b.myWorks(ctx, biliWorkbenchInput{Kind: "video", Page: page, PageSize: 30}, a.Cookie, a.ID, a.Nav)
		if err != nil {
			return nil, err
		}
		items, _ := biliMap(out)["items"].([]biliWorkItem)
		prior := len(works)
		for _, item := range items {
			if !seen[item.BVID] {
				works = append(works, item.BVID)
				seen[item.BVID] = true
			}
		}
		if biliMap(out)["has_more"] != true {
			total, err := strconv.Atoi(biliString(biliMap(out)["total"]))
			if err != nil || total != len(works) {
				return nil, errors.New("B 站作品分页数量发生变化，请稍后继续核对")
			}
			return works, nil
		}
		if prior == len(works) {
			return nil, errors.New("B 站作品分页没有前进")
		}
	}
}

func (c *creatorAutomation) recordBiliDanmakuScan(parent context.Context, db *sql.DB, scope string, job biliDanmakuBatch,
	works []string, events []creatorComment, limited bool, readErr error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
	defer cancel()
	c.biliDanmaku.mu.Lock()
	defer c.biliDanmaku.mu.Unlock()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	current, err := readBiliDanmakuBatch(ctx, tx, scope)
	if err != nil || current.ID != job.ID || current.State != "scanning" || current.Cursor != job.Cursor {
		return
	}
	var pause biliBackoff
	switch {
	case job.Works == nil && readErr != nil:
		job.Reason = readErr.Error()
	case job.Works == nil:
		job.Works, job.Reason = works, ""
	case errors.As(readErr, &pause):
		job.Reason = pause.Error()
	default:
		job.Cursor++
		if readErr != nil {
			job.Errors++
			job.Reason = "部分分 P 未能完整读取：" + readErr.Error()
		} else if strings.HasPrefix(job.Reason, "B 站接口 HTTP") {
			job.Reason = ""
		}
		if limited {
			job.Limited++
		}
	}
	if job.Works != nil && job.Cursor == len(job.Works) {
		job.State = "scanned"
	}
	if err := queueBiliDanmakuBatch(ctx, tx, scope, job, events, time.Now()); err != nil {
		return
	}
	if err := writeBiliDanmakuBatch(ctx, tx, scope, job); err == nil && tx.Commit() == nil && len(events) > 0 {
		c.requestWake("bilibili")
	}
}

func queueBiliDanmakuBatch(ctx context.Context, tx *sql.Tx, scope string, job biliDanmakuBatch, events []creatorComment, now time.Time) error {
	if len(events) == 0 {
		return nil
	}
	if err := creatorledger.CollectTx(ctx, tx, scope, events, now); err != nil {
		return err
	}
	work := events[0].Work
	round := localCheckpointKey("bili-danmaku-backfill", scope, job.ID, work)
	if _, err := tx.ExecContext(ctx, `INSERT INTO round(id,scope,work,start,due,manual,state) VALUES(?,?,?,?,?,1,'pending')
 ON CONFLICT(id) DO NOTHING`, round, scope, work, now.Unix(), now.Unix()); err != nil {
		return err
	}
	for _, event := range events {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO bili_danmaku_batch_target(scope,batch,work,id,already)
 SELECT scope,?,work,id,like_state='accepted' FROM event WHERE scope=? AND work=? AND id=?`, job.ID, scope, work, event.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE event SET round=?,like_state='queued' WHERE scope=? AND work=? AND id=?
 AND (round<>? OR like_state='off') AND like_state IN ('off','queued','failed','cancelled','uncertain')
 AND EXISTS(SELECT 1 FROM round WHERE id=? AND state NOT IN ('cancelled','hidden'))`, round, scope, work, event.ID, round, round); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE round SET state='pending',reason='',next=0,attempts=0
 WHERE id=? AND state='completed' AND EXISTS(SELECT 1 FROM event WHERE round=? AND like_state='queued')`, round, round); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM round WHERE scope=? AND work=? AND NOT EXISTS(SELECT 1 FROM event WHERE event.round=round.id)`, scope, work)
	return err
}

func (c *creatorAutomation) performBiliDanmaku(ctx context.Context, db *sql.DB, a creatorPlatformAccount, round creatorRound, event creatorComment) error {
	cid, id, ok := biliDanmakuTarget(event.ID)
	if !ok {
		return errors.New("弹幕编号无效")
	}
	b := c.chat.home.biliWorkbench
	lane := c.lane("bilibili")
	if time.Now().Before(lane.nextWrite) {
		return errBiliDanmakuWriteScheduled
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	check := func() (bool, error) {
		owner, err := c.chat.home.applicationOwner()
		if err != nil || owner.ID != a.Owner || owner.FishID != a.Fish || c.chat.stopping.Load() || a.Cookie != b.cookie() {
			return false, errors.New("B 站账号或工作站身份已变化")
		}
		if err := b.powerCheck(); err != nil {
			return false, err
		}
		if !round.Manual {
			setting, err := creatorledger.ReadSettings(ctx, db, a.Scope)
			if err != nil || !setting.DanmakuLikes || event.Time < setting.DanmakuSince {
				return false, err
			}
		}
		return creatorledger.ActionQueued(ctx, db, a.Scope, round.ID, event, "like_state")
	}
	if queued, err := check(); err != nil || !queued {
		return err
	}
	var permit videoPermit
	if b.coordinate != nil {
		p, e := b.coordinate(a.ID, event.Work, biliWorkbenchInput{Action: "like", Liked: true, Target: event.ID, expectedMID: a.ID})
		if e != nil {
			return e
		}
		permit = p
		defer permit.Close()
		if permit.Prior() == "accepted" {
			return creatorledger.SaveOutcome(ctx, db, a.Scope, event, "like_state", "accepted")
		}
	}
	liked, err := b.danmakuLiked(ctx, a.Cookie, cid, id)
	if err != nil {
		return err
	}
	if liked {
		return creatorledger.SaveOutcome(ctx, db, a.Scope, event, "like_state", "accepted")
	}
	csrf := biliplatform.CSRF(a.Cookie)
	if csrf == "" {
		return errors.New("B 站账号缺少互动授权，请重新登录")
	}
	if queued, err := check(); err != nil || !queued {
		return err
	}
	if permit != nil {
		if err := permit.Reserve(); err != nil {
			return err
		}
	}
	lane.nextWrite = time.Now().Add(time.Duration(6+rand.IntN(10)) * time.Second)
	_, err = b.api(ctx, biliDanmakuLike, url.Values{"oid": {cid}, "dmid": {id}, "op": {"1"}, "platform": {"web_player"}, "csrf": {csrf}}, a.Cookie, true)
	var response *biliResponseError
	already := errors.As(err, &response) && response.Code == 65006
	if permit != nil && (err == nil || already) {
		if e := permit.Finish("accepted"); e != nil {
			return e
		}
	}
	if already {
		return creatorledger.SaveOutcome(ctx, db, a.Scope, event, "like_state", "accepted")
	}
	if err != nil {
		return fmt.Errorf("弹幕点赞暂未确认：%w", err)
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err = db.ExecContext(save, "UPDATE event SET like_state='accepted',operation='dm-liked' WHERE scope=? AND work=? AND id=?", a.Scope, event.Work, event.ID)
	return err
}
