package station

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"time"

	"wechat-bot/internal/billing"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/websession"
)

var creatorUsageZone = time.FixedZone("Asia/Shanghai", 8*60*60)

type creatorUsageEntry struct {
	Category      string  `json:"category,omitempty"`
	Requests      int64   `json:"requests"`
	Reported      int64   `json:"reported_requests"`
	Input         int64   `json:"input_tokens"`
	Output        int64   `json:"output_tokens"`
	CacheHit      int64   `json:"cache_hit_tokens"`
	CacheReported int64   `json:"cache_reported_requests"`
	CostCNY       float64 `json:"estimated_cny"`
	CostUSD       float64 `json:"estimated_usd"`
	PricedCNY     int64   `json:"priced_cny_requests"`
	PricedUSD     int64   `json:"priced_usd_requests"`
}

type creatorUsageDay struct {
	Day   string              `json:"date"`
	Total creatorUsageEntry   `json:"total"`
	Items []creatorUsageEntry `json:"items"`
}

func creatorUsageScope(fish, owner, app string) string {
	return localCheckpointKey("creator-model-usage-v1", fish, owner, app)
}

// The observer is called only for actual model transport attempts. Recording
// is best effort so a local metrics write never changes an interaction result.
func creatorUsageObserver(data, fish, owner, app, work, category string) func(deepseek.Usage, map[string]float64) {
	if fish == "" || owner == "" || !isCreatorPersonaApp(app) || work != "" && !validCreatorWorkID(app, work) {
		return nil
	}
	scope := creatorUsageScope(fish, owner, app)
	return func(u deepseek.Usage, costs map[string]float64) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		db, err := openCreatorLedger(ctx, data)
		if err != nil {
			return
		}
		defer db.Close()
		if u.Time.IsZero() {
			u.Time = time.Now()
		}
		if !u.Reported {
			u.Input, u.Output, u.CacheHit = 0, 0, 0
		}
		cny, pricedCNY := costs["CNY"]
		usd, pricedUSD := costs["USD"]
		_, _ = db.ExecContext(ctx, `INSERT INTO creator_model_usage(scope,day,work,category,requests,reported,input,output,cache_hit,cache_reported,cost_cny,cost_usd,priced_cny,priced_usd)
 VALUES(?,?,?,?,1,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(scope,day,work,category) DO UPDATE SET requests=requests+1,reported=reported+excluded.reported,
 input=input+excluded.input,output=output+excluded.output,cache_hit=cache_hit+excluded.cache_hit,
 cache_reported=cache_reported+excluded.cache_reported, cost_cny=cost_cny+excluded.cost_cny, cost_usd=cost_usd+excluded.cost_usd,
 priced_cny=priced_cny+excluded.priced_cny, priced_usd=priced_usd+excluded.priced_usd`, scope, u.Time.In(creatorUsageZone).Format(time.DateOnly),
			work, category, u.Reported, u.Input, u.Output, u.CacheHit, u.CacheHitKnown(), cny, usd, pricedCNY, pricedUSD)
	}
}

func (c *localChatService) creatorTextUsage(settings LocalModelSettings, a creatorPlatformAccount, work, category string) func(deepseek.Usage) {
	record := creatorUsageObserver(c.home.dataDir, a.Fish, a.Owner, a.App, work, category)
	if record == nil {
		return nil
	}
	config := c.models.creatorBillingConfig(settings)
	return func(usage deepseek.Usage) {
		var costs map[string]float64
		if usage.Reported && usage.CacheHitKnown() {
			dir := stationBillingDir(c.home.dataDir)
			if os.MkdirAll(dir, 0700) == nil {
				if ledger, err := billing.Open(dir); err == nil {
					costs, _, _ = ledger.Estimate(config, usage)
				}
			}
		}
		record(usage, costs)
	}
}

type creatorVisualUsageKey struct{}

func withCreatorVisualUsage(ctx context.Context, app, work string) context.Context {
	return context.WithValue(ctx, creatorVisualUsageKey{}, [2]string{app, work})
}

func queryCreatorUsage(ctx context.Context, db *sql.DB, scope, date, work string) (creatorUsageDay, error) {
	result := creatorUsageDay{Day: date, Items: []creatorUsageEntry{}}
	query := `SELECT category,SUM(requests),SUM(reported),SUM(input),SUM(output),SUM(cache_hit),SUM(cache_reported),
 SUM(cost_cny),SUM(cost_usd),SUM(priced_cny),SUM(priced_usd)
 FROM creator_model_usage WHERE scope=?`
	args := []any{scope}
	if date != "all" {
		query += " AND day=?"
		args = append(args, date)
	}
	if work != "" {
		query += " AND work=?"
		args = append(args, work)
	}
	rows, err := db.QueryContext(ctx, query+" GROUP BY category ORDER BY category", args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var item creatorUsageEntry
		if err := rows.Scan(&item.Category, &item.Requests, &item.Reported, &item.Input, &item.Output, &item.CacheHit, &item.CacheReported, &item.CostCNY, &item.CostUSD, &item.PricedCNY, &item.PricedUSD); err != nil {
			return result, err
		}
		result.Items = append(result.Items, item)
		result.Total.Requests += item.Requests
		result.Total.Reported += item.Reported
		result.Total.Input += item.Input
		result.Total.Output += item.Output
		result.Total.CacheHit += item.CacheHit
		result.Total.CacheReported += item.CacheReported
		result.Total.CostCNY += item.CostCNY
		result.Total.CostUSD += item.CostUSD
		result.Total.PricedCNY += item.PricedCNY
		result.Total.PricedUSD += item.PricedUSD
	}
	return result, rows.Err()
}

func (h *localHomeService) creatorUsageRoutes(owner *websession.Store, mux *http.ServeMux, app string) {
	mux.HandleFunc("GET /api/local/apps/"+app+"/workbench/usage", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		work := r.URL.Query().Get("work_id")
		if !isCreatorPersonaApp(app) {
			websession.Fail(w, 404, "此应用未提供消耗看板")
			return
		}
		date := r.URL.Query().Get("date")
		if _, err := time.Parse(time.DateOnly, date); err != nil && date != "all" || work != "" && !validCreatorWorkID(app, work) {
			websession.Fail(w, 400, "日期或作品编号无效")
			return
		}
		current, err := h.applicationOwner()
		if err != nil {
			websession.Fail(w, 409, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		db, err := openCreatorLedger(ctx, h.dataDir)
		if err != nil {
			websession.Fail(w, 503, "本地消耗记录暂不可读")
			return
		}
		defer db.Close()
		result, err := queryCreatorUsage(ctx, db, creatorUsageScope(current.FishID, current.ID, app), date, work)
		if err != nil {
			websession.Fail(w, 503, "本地消耗记录暂不可读")
			return
		}
		latest, err := h.applicationOwner()
		_, _, loggedIn := owner.Lookup(r)
		if err != nil || latest != current || !loggedIn {
			websession.Fail(w, 409, "主人或登录状态已变化，请刷新后重试")
			return
		}
		websession.Respond(w, 200, result)
	}))
}

func (h *localChatService) modelBalance(owner *websession.Store, query func(*deepseek.Client, context.Context) (deepseek.Balance, error)) http.HandlerFunc {
	return owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		current := h.modelQueryGuard(owner, r)
		if current == nil {
			websession.Fail(w, 409, "当前应用或主人身份不可用")
			return
		}
		h.models.mu.Lock()
		record, err := h.models.readLocked()
		h.models.mu.Unlock()
		if err != nil || record.APIKey == "" {
			websession.Fail(w, 409, "请先配置工作站聊天模型")
			return
		}
		if !billing.Official(billing.ModelConfig{Provider: record.Provider, BaseURL: record.BaseURL, Model: record.Model}) {
			websession.Fail(w, 409, "当前聊天模型服务未提供余额查询")
			return
		}
		client, err := deepseek.NewWithAPIKey(deepseek.Config{BaseURL: record.BaseURL, Model: record.Model}, record.APIKey)
		if err != nil {
			websession.Fail(w, 409, "当前聊天模型配置不可用")
			return
		}
		defer client.CloseIdleConnections()
		if !current(record.LocalModelSettings) {
			websession.Fail(w, 409, "模型设置或登录已变化，请刷新后重试")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		result, err := query(client, ctx)
		if !current(record.LocalModelSettings) {
			websession.Fail(w, 409, "模型设置或登录已变化，请刷新后重试")
			return
		}
		if err != nil {
			websession.Fail(w, 502, "模型账户余额暂不可查")
			return
		}
		websession.Respond(w, 200, result)
	})
}
